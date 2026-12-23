//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/middleware"
	"github.com/JuszJo/api-reliability/internal/routes"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

type testEnv struct {
	server  *httptest.Server
	client  *http.Client
	pool    *pgxpool.Pool
	queries *database.Queries
	cfg     config.EnvConfig
}

func newTestEnv(t *testing.T, nodeEnv string) *testEnv {
	t.Helper()

	envPath := filepath.Join("..", ".env.test")
	_ = godotenv.Load(envPath)

	cfg := config.New()
	if nodeEnv != "" {
		cfg.NodeENV = nodeEnv
	}

	ctx := context.Background()
	poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("parse DATABASE_URL: %v", err)
	}
	if cfg.PGProvider == "supabase" {
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	t.Cleanup(pool.Close)

	queries := database.New(pool)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	mux := http.NewServeMux()
	routes.RegisterRoutes(mux, cfg, queries, pool)

	handler := middleware.Recoverer(logger)(
		middleware.RequestLogger(logger)(
			middleware.CORSMiddleware(middleware.CORSConfig{
				AllowedOrigins: []string{"*"},
				MaxAgeSeconds:  600,
			})(mux),
		),
	)

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return &testEnv{
		server:  srv,
		client:  srv.Client(),
		pool:    pool,
		queries: queries,
		cfg:     cfg,
	}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

func uniqueEmail(prefix string) string {
	return fmt.Sprintf("%s-%d@example.com", prefix, time.Now().UnixNano())
}

func deleteUserByEmail(t *testing.T, env *testEnv, email string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM users WHERE LOWER(email) = LOWER($1)`, strings.TrimSpace(email))
	})
}

func postJSON(t *testing.T, env *testEnv, path string, payload any) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	if s, ok := payload.(string); ok {
		buf.WriteString(s)
	} else if payload != nil {
		if err := json.NewEncoder(&buf).Encode(payload); err != nil {
			t.Fatalf("encode json: %v", err)
		}
	}
	req, err := http.NewRequest(http.MethodPost, env.server.URL+path, &buf)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("request %s failed: %v", path, err)
	}
	return resp, readBody(t, resp)
}

func doAuthJSON(t *testing.T, env *testEnv, method, path, token string, payload any) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		if s, ok := payload.(string); ok {
			buf.WriteString(s)
		} else {
			if err := json.NewEncoder(&buf).Encode(payload); err != nil {
				t.Fatalf("encode json: %v", err)
			}
		}
	}
	req, err := http.NewRequest(method, env.server.URL+path, &buf)
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, path, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("request %s %s failed: %v", method, path, err)
	}
	return resp, readBody(t, resp)
}

func decodeEnvelopeData(t *testing.T, body string) map[string]any {
	t.Helper()
	var env struct {
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode response json %q: %v", body, err)
	}
	if env.Message != "success" {
		t.Fatalf("expected message=success, got %q (body=%q)", env.Message, body)
	}
	return env.Data
}

func decodeErrorField(t *testing.T, body string) string {
	t.Helper()
	var env struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode error json %q: %v", body, err)
	}
	return env.Error
}

func signupAndLogin(t *testing.T, env *testEnv, prefix string) (userID string, token string) {
	t.Helper()
	email := uniqueEmail(prefix)
	password := "StrongPass123!"

	// Register user cleanup first so LIFO t.Cleanup deletes projects before users.
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM users WHERE LOWER(email) = LOWER($1)`, email)
	})

	resp, body := postJSON(t, env, "/signup", map[string]any{
		"first_name": "Proj",
		"last_name":  "Tester",
		"email":      email,
		"password":   password,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("signup %s expected 201, got %d (body=%q)", prefix, resp.StatusCode, body)
	}
	signupData := decodeEnvelopeData(t, body)
	userID, _ = signupData["id"].(string)

	// Delete any projects belonging to this user before the user row is removed.
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM projects WHERE user_id = $1`, userID)
	})

	loginResp, loginBody := postJSON(t, env, "/login", map[string]any{
		"email":    email,
		"password": password,
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login %s expected 200, got %d (body=%q)", prefix, loginResp.StatusCode, loginBody)
	}
	loginData := decodeEnvelopeData(t, loginBody)
	token, _ = loginData["token"].(string)
	if token == "" {
		t.Fatalf("expected non-empty token for %s", prefix)
	}
	return userID, token
}

func createTestProject(t *testing.T, env *testEnv, token, name string) string {
	t.Helper()
	resp, body := doAuthJSON(t, env, http.MethodPost, "/projects", token, map[string]any{
		"name": name,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create project %q expected 200, got %d (body=%q)", name, resp.StatusCode, body)
	}
	data := decodeEnvelopeData(t, body)
	id, _ := data["id"].(string)
	if id == "" {
		t.Fatalf("expected non-empty project id, got %+v", data)
	}
	return id
}

func registerMonitorCleanup(t *testing.T, env *testEnv, userID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = env.pool.Exec(ctx, `
			DELETE FROM outbox_jobs
			WHERE queue_name = 'monitor'
			  AND payload->>'id' IN (
				SELECT m.id::text
				FROM monitors m
				JOIN projects p ON p.id = m.project_id
				WHERE p.user_id = $1
			  )`, userID)
		_, _ = env.pool.Exec(ctx, `
			DELETE FROM check_results
			WHERE monitor_id IN (
				SELECT m.id
				FROM monitors m
				JOIN projects p ON p.id = m.project_id
				WHERE p.user_id = $1
			)`, userID)
		_, _ = env.pool.Exec(ctx, `
			DELETE FROM monitors
			WHERE project_id IN (
				SELECT id FROM projects WHERE user_id = $1
			)`, userID)
	})
}

func validMonitorPayload() map[string]any {
	return map[string]any{
		"name":             "API Health",
		"url":              "https://example.com:443/health",
		"method":           "GET",
		"interval_seconds": 60,
		"timeout_ms":       5000,
		"expected_status":  200,
		"headers":          map[string]string{"X-Custom": "value"},
		"query_params":     map[string]string{"v": "1"},
	}
}

func buildServiceBinary(t *testing.T, pkg, name string) string {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	binPath := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binPath, pkg)
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s failed: %v\n%s", pkg, err, out)
	}
	return binPath
}

func startServiceProcess(t *testing.T, binPath string, extraEnv ...string) *strings.Builder {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	cmd := exec.Command(binPath)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), extraEnv...)
	var logs strings.Builder
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s failed: %v", binPath, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
		}
	})
	return &logs
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, fn func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		ok, err := fn()
		if err != nil {
			lastErr = err
		} else if ok {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("timed out waiting for %s (lastErr=%v)", desc, lastErr)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func cleanupBullMQMonitor(t *testing.T, env *testEnv, monitorID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = env.pool.Exec(ctx, `DELETE FROM bullmq."repeat" WHERE id = $1`, monitorID)
	})
}
