package worker

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
	"uuid"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	bullmq "github.com/taskforcesh/bullmq-go"
)

type MonitorCheckPayload struct {
	database.Monitor
}

var errBlockedTarget = errors.New("blocked target")

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), // 6to4
}

func isBlockedIP(ip netip.Addr) bool {
	ip = ip.Unmap() // catches ::ffff:127.0.0.1
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Runs after DNS resolution, on the exact IP about to be dialed, for every
// connection including redirect hops. This is what defeats DNS rebinding.
func safeControl(network, address string, _ syscall.RawConn) error {
	if network != "tcp4" && network != "tcp6" {
		return errBlockedTarget
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || (port != "80" && port != "443") {
		return errBlockedTarget
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || isBlockedIP(ip) {
		return errBlockedTarget
	}
	return nil
}

var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil, // never honor HTTP_PROXY from the environment
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
			Control: safeControl,
		}).DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		DisableCompression:     true,
		ForceAttemptHTTP2:      true,
		// MaxIdleConns:           100,
		// IdleConnTimeout:        30 * time.Second,
		DisableKeepAlives: true,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Only follow same-host redirects (http->https, trailing slash).
		// Anything else is returned as-is, so custom secret headers
		// never travel to a different host.
		if len(via) > 3 || req.URL.Hostname() != via[0].URL.Hostname() {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

const (
	maxNameLen            = 100
	maxURLLen             = 2048
	maxIntervalSeconds    = 86400
	maxTimeoutMs          = 30000
	maxBodyBytes          = 64 << 10
	maxHeaderCount        = 20
	maxHeaderBytes        = 8 << 10
	maxQueryParamsBytes   = 4 << 10
	maxMonitorsPerProject = 10
)

type checkJobData struct {
	ID uuid.UUID `json:"id"`
}

func validateTargetURL(raw string) error {
	if len(raw) > maxURLLen {
		return errors.New("monitor url error")
	}

	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return errors.New("monitor url error")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("monitor url error")
	}
	if u.User != nil {
		return errors.New("monitor url error")
	}
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		return errors.New("monitor url error")
	}
	if net.ParseIP(u.Hostname()) != nil {
		return errors.New("monitor url error")
	}

	return nil
}

func processMonitorCheck(ctx context.Context, job *bullmq.Job, queries *database.Queries) (any, error) {
	var data checkJobData
	if err := job.DecodeData(&data); err != nil || data.ID == uuid.Nil() {
		return nil, bullmq.NewUnrecoverableError("invalid monitor payload")
	}

	// Load the current row. Skips deleted, deactivated and suspended monitors.
	m, err := queries.GetMonitorForCheck(ctx, data.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// Same function the create handler uses (move it to a shared package).
	if err := validateTargetURL(m.Url); err != nil {
		return nil, bullmq.NewUnrecoverableError("invalid monitor URL")
	}
	parsedURL, _ := url.Parse(m.Url)

	q := parsedURL.Query()
	for k, v := range m.QueryParams {
		q.Set(k, v)
	}
	parsedURL.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(m.TimeoutMs)*time.Millisecond)
	defer cancel()

	var reqBody io.Reader
	if len(m.Body) > 0 && string(m.Body) != "null" {
		reqBody = bytes.NewReader(m.Body)
	}

	req, err := http.NewRequestWithContext(reqCtx, m.Method, parsedURL.String(), reqBody)
	if err != nil {
		return nil, bullmq.NewUnrecoverableError("could not create request")
	}

	for k, v := range m.Headers {
		req.Header.Set(k, v)
	}
	if m.BodyContentType.Valid {
		req.Header.Set("Content-Type", m.BodyContentType.String)
	}
	req.Header.Set("User-Agent", "Gomon-Monitor/1.0 (+https://api-reliability-frontend.vercel.app/abuse)")

	start := time.Now()
	resp, reqErr := httpClient.Do(req)
	elapsed := time.Since(start)

	result := database.InsertCheckResultParams{
		MonitorID:      m.ID,
		CheckedAt:      pgtype.Timestamptz{Time: start, Valid: true},
		ResponseTimeMs: pgtype.Int4{Int32: int32(elapsed.Milliseconds()), Valid: true},
	}

	if reqErr != nil {
		log.Printf("monitor %v check failed: %v", m.ID, reqErr) // raw error stays in logs
		result.ErrorMessage = pgtype.Text{String: categorizeError(reqErr), Valid: true}
	} else {
		defer resp.Body.Close()

		result.StatusCode = pgtype.Int4{Int32: int32(resp.StatusCode), Valid: true}
		result.Success = resp.StatusCode == int(m.ExpectedStatus)
	}

	if err := queries.InsertCheckResult(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

func categorizeError(err error) string {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var netErr net.Error

	switch {
	case errors.Is(err, errBlockedTarget):
		return "target not allowed"
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return "request timed out"
	case errors.As(err, &dnsErr):
		return "dns lookup failed"
	case errors.As(err, &certErr):
		return "tls certificate error"
	default:
		return "request failed"
	}
}

func processOutboxTestCheck(job *bullmq.Job) (any, error) {
	var payload any

	if err := job.DecodeData(&payload); err != nil {
		return nil, bullmq.NewUnrecoverableError("invalid payload: %v", err)
	}

	log.Println(payload)

	return nil, nil
}
