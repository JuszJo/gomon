//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

// TC-H1: API liveness (GET / and GET /healthz)
func TestAPILiveness(t *testing.T) {
	env := newTestEnv(t, "development")

	for _, path := range []string{"/", "/healthz"} {
		t.Run("GET "+path, func(t *testing.T) {
			resp, err := env.client.Get(env.server.URL + path)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			body := readBody(t, resp)

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status 200, got %d (body=%q)", resp.StatusCode, body)
			}
			if body != "ok" {
				t.Fatalf("expected body %q, got %q", "ok", body)
			}
		})
	}
}

// TC-H3: Dev-only route gating (POST /test/outbox)
func TestDevOnlyRouteGating(t *testing.T) {
	t.Run("development inserts outbox job", func(t *testing.T) {
		env := newTestEnv(t, "development")
		ctx := context.Background()

		var beforeCount int
		if err := env.pool.QueryRow(ctx,
			`SELECT COUNT(*) FROM outbox_jobs WHERE queue_name = 'outbox_test' AND job_name = 'test_monitor_job'`,
		).Scan(&beforeCount); err != nil {
			t.Fatalf("count before: %v", err)
		}

		// Record the timestamp so cleanup only removes the row created by this test.
		startedAt := time.Now().Add(-1 * time.Second)

		req, err := http.NewRequest(http.MethodPost, env.server.URL+"/test/outbox", nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		body := readBody(t, resp)

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d (body=%q)", resp.StatusCode, body)
		}

		var got struct {
			Message string `json:"message"`
			Data    any    `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("invalid json %q: %v", body, err)
		}
		if got.Message != "success" || got.Data != nil {
			t.Fatalf("unexpected envelope: %+v", got)
		}

		var insertedID string
		err = env.pool.QueryRow(ctx,
			`SELECT id::text FROM outbox_jobs
			 WHERE queue_name = 'outbox_test'
			   AND job_name = 'test_monitor_job'
			   AND created_at >= $1
			 ORDER BY created_at DESC
			 LIMIT 1`,
			startedAt,
		).Scan(&insertedID)
		if err != nil {
			t.Fatalf("expected outbox_jobs row to be inserted: %v", err)
		}

		t.Cleanup(func() {
			_, _ = env.pool.Exec(context.Background(), `DELETE FROM outbox_jobs WHERE id = $1`, insertedID)
		})
	})

	t.Run("production returns 404", func(t *testing.T) {
		env := newTestEnv(t, "production")

		req, err := http.NewRequest(http.MethodPost, env.server.URL+"/test/outbox", nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		body := readBody(t, resp)

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected status 404, got %d (body=%q)", resp.StatusCode, body)
		}
	})
}

// TC-H2: Microservice health endpoints (outbox & runner on :3000 with SERVER_MODE=true)
func TestMicroserviceHealth(t *testing.T) {
	services := []struct {
		name string
		pkg  string
	}{
		{name: "outbox", pkg: "./cmd/outbox"},
		{name: "runner", pkg: "./cmd/runner"},
	}

	tmpDir := t.TempDir()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	for _, svc := range services {
		t.Run(svc.name, func(t *testing.T) {
			binPath := filepath.Join(tmpDir, svc.name)
			build := exec.Command("go", "build", "-o", binPath, svc.pkg)
			build.Dir = repoRoot
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build %s failed: %v\n%s", svc.name, err, out)
			}

			cmd := exec.Command(binPath)
			cmd.Dir = repoRoot
			cmd.Env = append(os.Environ(), "SERVER_MODE=true")
			var logs strings.Builder
			cmd.Stdout = &logs
			cmd.Stderr = &logs

			if err := cmd.Start(); err != nil {
				t.Fatalf("start %s failed: %v", svc.name, err)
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

			client := &http.Client{Timeout: 2 * time.Second}
			ready := false
			for i := 0; i < 30; i++ {
				resp, err := client.Get("http://127.0.0.1:3000/healthz")
				if err == nil {
					_ = resp.Body.Close()
					ready = true
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
			if !ready {
				t.Fatalf("%s did not become ready on :3000\nlogs:\n%s", svc.name, logs.String())
			}

			for _, path := range []string{"/", "/healthz"} {
				resp, err := client.Get("http://127.0.0.1:3000" + path)
				if err != nil {
					t.Fatalf("%s GET %s failed: %v", svc.name, path, err)
				}
				body := readBody(t, resp)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%s GET %s: expected 200, got %d (body=%q)", svc.name, path, resp.StatusCode, body)
				}
				if body != "ok" {
					t.Fatalf("%s GET %s: expected body %q, got %q", svc.name, path, "ok", body)
				}
			}
		})
	}
}
