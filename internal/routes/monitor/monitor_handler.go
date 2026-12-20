package monitor

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/httpx"
	"github.com/JuszJo/api-reliability/internal/middleware"
	"github.com/JuszJo/api-reliability/internal/response"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type routeContext struct {
	queries   *database.Queries
	jwtSecret string
	pool      *pgxpool.Pool
}

func NewRouteContext(queries *database.Queries, jwtSecret string, pool *pgxpool.Pool) *routeContext {
	return &routeContext{queries: queries, jwtSecret: jwtSecret, pool: pool}
}

type createMonitorRequestBody struct {
	Name            string            `json:"name"`
	Url             string            `json:"url"`
	Method          string            `json:"method"`
	IntervalSeconds int32             `json:"interval_seconds"`
	TimeoutMs       int32             `json:"timeout_ms"`
	ExpectedStatus  int32             `json:"expected_status"`
	Headers         map[string]string `json:"headers"`
	QueryParams     map[string]string `json:"query_params"`
	Body            json.RawMessage   `json:"body"`
	BodyContentType string            `json:"body_content_type"`
}

type MonitorSync struct {
	ID              uuid.UUID          `json:"id"`
	IsActive        bool               `json:"is_active"`
	IntervalSeconds int32              `json:"interval_seconds"`
	SuspendedAt     pgtype.Timestamptz `json:"suspended_at"`
}

type setMonitorStatusBody struct {
	IsActive *bool `json:"is_active"`
}

// var methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}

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

// target verification for other methods.
var allowedMethods = map[string]bool{"GET": true, "HEAD": true}

var allowedContentTypes = map[string]bool{
	"application/json":                  true,
	"application/x-www-form-urlencoded": true,
	"text/plain":                        true,
}

var headerNameRe = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

var blockedHeaders = map[string]bool{
	"Host": true, "Content-Length": true, "Content-Type": true,
	"Transfer-Encoding": true, "Connection": true, "Upgrade": true,
	"Te": true, "Trailer": true, "Expect": true, "Proxy-Authorization": true,
	"X-Forwarded-For": true, "X-Forwarded-Host": true, "X-Forwarded-Proto": true,
	"X-Real-Ip": true, "Forwarded": true, "Via": true,
}

func badRequest(msg string) error {
	return &httpx.HTTPError{Status: http.StatusBadRequest, Message: msg}
}

func validateTargetURL(raw string) error {
	if len(raw) > maxURLLen {
		return badRequest("url is too long")
	}

	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return badRequest("invalid url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return badRequest("url must start with http:// or https://")
	}
	if u.User != nil {
		return badRequest("credentials in the url are not allowed")
	}
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		return badRequest("only ports 80 and 443 are allowed")
	}
	if net.ParseIP(u.Hostname()) != nil {
		return badRequest("ip addresses are not allowed, use a hostname")
	}

	return nil
}

func (b *createMonitorRequestBody) validate() error {
	b.Name = strings.TrimSpace(b.Name)
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > maxNameLen {
		return badRequest("name must be 1 to 100 characters")
	}

	b.Url = strings.TrimSpace(b.Url)
	if err := validateTargetURL(b.Url); err != nil {
		return err
	}

	b.Method = strings.ToUpper(strings.TrimSpace(b.Method))
	if !allowedMethods[b.Method] {
		return badRequest("method must be GET or HEAD")
	}

	if b.IntervalSeconds < 30 || b.IntervalSeconds > maxIntervalSeconds {
		return badRequest("interval_seconds must be between 30 and 86400")
	}

	if b.TimeoutMs <= 0 || b.TimeoutMs > maxTimeoutMs {
		return badRequest("timeout_ms must be between 1 and 30000")
	}
	if int64(b.TimeoutMs) >= int64(b.IntervalSeconds)*1000 {
		return badRequest("timeout must be shorter than the interval")
	}

	if b.ExpectedStatus < 100 || b.ExpectedStatus > 599 {
		return badRequest("expected_status must be between 100 and 599")
	}

	// headers
	if len(b.Headers) > maxHeaderCount {
		return badRequest("too many headers")
	}
	total := 0
	for k, v := range b.Headers {
		if !headerNameRe.MatchString(k) {
			return badRequest("invalid header name: " + k)
		}
		if blockedHeaders[http.CanonicalHeaderKey(k)] {
			return badRequest("header not allowed: " + k)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return badRequest("invalid header value for " + k)
		}
		total += len(k) + len(v)
	}
	if total > maxHeaderBytes {
		return badRequest("headers are too large")
	}

	// query params (size only, they get URL-encoded when the request is built)
	qp := 0
	for k, v := range b.QueryParams {
		qp += len(k) + len(v)
	}
	if qp > maxQueryParamsBytes {
		return badRequest("query_params are too large")
	}

	// body: treat JSON null and empty as "no body"
	if len(bytes.TrimSpace(b.Body)) == 0 || bytes.Equal(bytes.TrimSpace(b.Body), []byte("null")) {
		b.Body = nil
	}

	if b.Body == nil {
		if b.BodyContentType != "" {
			return badRequest("body_content_type requires a body")
		}
		return nil
	}

	if b.Method == "GET" || b.Method == "HEAD" {
		return badRequest("GET and HEAD requests cannot have a body")
	}
	if len(b.Body) > maxBodyBytes {
		return badRequest("body is too large")
	}
	if !json.Valid(b.Body) {
		return badRequest("body must be valid json")
	}
	if !allowedContentTypes[b.BodyContentType] {
		return badRequest("unsupported body_content_type")
	}

	return nil
}

func (r_ctx *routeContext) HandleCreateMonitor(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")

		return
	}

	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	var body createMonitorRequestBody

	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		response.WriteJSONError(w, http.StatusBadRequest, "invalid json")

		return
	}

	if err := body.validate(); err != nil {
		httpx.HandleError(w, err)
		return
	}

	if body.Headers == nil {
		body.Headers = map[string]string{}
	}
	if body.QueryParams == nil {
		body.QueryParams = map[string]string{}
	}

	tx, err := r_ctx.pool.BeginTx(r.Context(), pgx.TxOptions{})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	defer func() { _ = tx.Rollback(r.Context()) }()

	qtx := r_ctx.queries.WithTx(tx)

	project, err := qtx.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId})

	if err != nil {
		httpx.HandleError(w, err)

		return
	}

	if err := qtx.LockProject(r.Context(), project.ID); err != nil {
		httpx.HandleError(w, err)

		return
	}

	n, err := qtx.CountProjectMonitors(r.Context(), project.ID)
	if err != nil {
		httpx.HandleError(w, err)

		return
	}
	if n >= maxMonitorsPerProject {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusForbidden, Message: "monitor limit reached"})
		return
	}

	// pg

	monitor, err := qtx.CreateMonitor(r.Context(), database.CreateMonitorParams{
		ProjectID:       project.ID,
		Name:            body.Name,
		Url:             body.Url,
		Method:          body.Method,
		IntervalSeconds: body.IntervalSeconds,
		TimeoutMs:       body.TimeoutMs,
		ExpectedStatus:  body.ExpectedStatus,
		Headers:         body.Headers,
		QueryParams:     body.QueryParams,
		Body:            body.Body,
		BodyContentType: pgtype.Text{String: body.BodyContentType, Valid: body.BodyContentType != ""},
	})

	if err != nil {
		httpx.HandleError(w, err)

		return
	}

	payload, err := json.Marshal(MonitorSync{
		ID:              monitor.ID,
		IsActive:        monitor.IsActive,
		IntervalSeconds: monitor.IntervalSeconds,
		SuspendedAt:     monitor.SuspendedAt,
	})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	_, err = qtx.EnqueueOutboxJob(r.Context(), database.EnqueueOutboxJobParams{
		QueueName: "monitor",
		JobName:   "monitor_job",
		Payload:   payload,
	})

	if err != nil {
		httpx.HandleError(w, err)

		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		httpx.HandleError(w, err)
		return
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, monitor)
}

func (r_ctx *routeContext) HandleGetMonitors(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")

		return
	}

	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	_, err = r_ctx.queries.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId})

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	monitors, err := r_ctx.queries.ListMonitorsByProject(r.Context(), projectId)

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, monitors)
}

func (r_ctx *routeContext) HandleGetSingleMonitor(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")

		return
	}

	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	monitorId, err := uuid.Parse(r.PathValue("monitorId"))

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid monitor id"})

		return
	}

	_, err = r_ctx.queries.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId})

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	monitor, err := r_ctx.queries.GetMonitor(r.Context(), database.GetMonitorParams{ID: monitorId, ProjectID: projectId})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	stats, err := r_ctx.queries.GetMonitorStats(r.Context(), database.GetMonitorStatsParams{MonitorID: monitorId, Secs: 86400})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, map[string]any{
		"monitor": monitor,
		"stats":   stats,
	})
}

func (r_ctx *routeContext) HandleGetMonitorStats(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))
	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})
		return
	}
	monitorId, err := uuid.Parse(r.PathValue("monitorId"))
	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid monitor id"})
		return
	}

	// default 24h; clamp so the doubled window stays cheap (60s to 30 days)
	secs := 86400
	if v := r.URL.Query().Get("secs"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 60 || n > 30*24*3600 {
			httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid secs"})
			return
		}
		secs = n
	}

	if _, err = r_ctx.queries.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId}); err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})
		return
	}
	// ownership check: the monitor must belong to this project
	if _, err = r_ctx.queries.GetMonitor(r.Context(), database.GetMonitorParams{ID: monitorId, ProjectID: projectId}); err != nil {
		httpx.HandleError(w, err)
		return
	}

	current, err := r_ctx.queries.GetMonitorStats(r.Context(), database.GetMonitorStatsParams{MonitorID: monitorId, Secs: float64(secs)})
	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	prev, err := r_ctx.queries.GetMonitorPreviousStats(r.Context(), database.GetMonitorPreviousStatsParams{MonitorID: monitorId, Secs: float64(secs)})
	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	// no checks in the previous window means there is nothing to compare against
	var previous any
	if prev.TotalChecks > 0 {
		previous = prev
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, map[string]any{
		"window_secs": secs,
		"stats":       current,
		"previous":    previous,
	})
}

// aim for roughly 96 points per chart, snapped to a tidy bucket size
func bucketFor(secs int) int {
	for _, b := range []int{60, 120, 300, 600, 900, 1800, 3600, 7200, 14400, 28800} {
		if b*96 >= secs {
			return b
		}
	}
	return 28800
}

func (r_ctx *routeContext) HandleGetMonitorSeries(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))
	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})
		return
	}
	monitorId, err := uuid.Parse(r.PathValue("monitorId"))
	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid monitor id"})
		return
	}

	// default 24h; clamp so the doubled window stays cheap (60s to 30 days)
	secs := 86400
	if v := r.URL.Query().Get("secs"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 60 || n > 30*24*3600 {
			httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid secs"})
			return
		}
		secs = n
	}

	if _, err = r_ctx.queries.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId}); err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})
		return
	}
	// ownership check: the monitor must belong to this project
	if _, err = r_ctx.queries.GetMonitor(r.Context(), database.GetMonitorParams{ID: monitorId, ProjectID: projectId}); err != nil {
		httpx.HandleError(w, err)
		return
	}

	bucket := bucketFor(secs)

	rows, err := r_ctx.queries.GetMonitorSeries(r.Context(), database.GetMonitorSeriesParams{
		MonitorID: monitorId, Secs: float64(secs), BucketSecs: float64(bucket),
	})
	if err != nil {
		httpx.HandleError(w, err)
		return
	}
	if rows == nil {
		rows = []database.GetMonitorSeriesRow{} // so the JSON is [] and not null
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, map[string]any{
		"window_secs": secs,
		"bucket_secs": bucket,
		"points":      rows,
	})
}

func (r_ctx *routeContext) HandleGetMonitorUptimeTimeline(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))
	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})
		return
	}
	monitorId, err := uuid.Parse(r.PathValue("monitorId"))
	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid monitor id"})
		return
	}

	// default 24h; maximum 30 days
	secs := 86400
	if v := r.URL.Query().Get("secs"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 60 || n > 30*24*3600 {
			httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid secs"})
			return
		}
		secs = n
	}

	if _, err = r_ctx.queries.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId}); err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})
		return
	}

	// ownership check: the monitor must belong to this project
	if _, err = r_ctx.queries.GetMonitor(r.Context(), database.GetMonitorParams{ID: monitorId, ProjectID: projectId}); err != nil {
		httpx.HandleError(w, err)
		return
	}

	rows, err := r_ctx.queries.GetMonitorUptimeTimeline(r.Context(), database.GetMonitorUptimeTimelineParams{
		MonitorID:     monitorId,
		WindowSeconds: float64(secs),
	})
	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	bis := 0

	if rows == nil {
		rows = []database.GetMonitorUptimeTimelineRow{}
	} else {
		bis = int(rows[0].BucketIntervalSeconds)
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, map[string]any{
		"window_secs":             secs,
		"timeline":                rows,
		"bucket_interval_seconds": bis,
	})
}

func (r_ctx *routeContext) HandleSetMonitorActive(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")

		return
	}

	userId, _ := uuid.Parse(claims.UserID)

	projectId, err := uuid.Parse(r.PathValue("projectId"))

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	var body setMonitorStatusBody

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteJSONError(w, http.StatusBadRequest, "invalid json")

		return
	}

	if body.IsActive == nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: 400, Message: "invalid active flag"})

		return
	}

	active := *body.IsActive

	monitorId, err := uuid.Parse(r.PathValue("monitorId"))

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid monitor id"})

		return
	}

	tx, err := r_ctx.pool.BeginTx(r.Context(), pgx.TxOptions{})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	defer func() { _ = tx.Rollback(r.Context()) }()

	qtx := r_ctx.queries.WithTx(tx)

	_, err = qtx.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: userId})

	if err != nil {
		httpx.HandleError(w, &httpx.HTTPError{Status: http.StatusBadRequest, Message: "invalid project id"})

		return
	}

	result, err := qtx.SetMonitorActive(r.Context(), database.SetMonitorActiveParams{ID: monitorId, ProjectID: projectId, IsActive: active})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	payload, err := json.Marshal(MonitorSync{
		ID:              result.ID,
		IsActive:        result.IsActive,
		IntervalSeconds: result.IntervalSeconds,
		SuspendedAt:     result.SuspendedAt,
	})

	if err != nil {
		httpx.HandleError(w, err)
		return
	}

	_, err = qtx.EnqueueOutboxJob(r.Context(), database.EnqueueOutboxJobParams{
		QueueName: "monitor",
		JobName:   "monitor_job",
		Payload:   payload,
	})

	if err != nil {
		httpx.HandleError(w, err)

		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		httpx.HandleError(w, err)
		return
	}

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, result)
}
