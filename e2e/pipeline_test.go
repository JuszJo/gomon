//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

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

// TC-E1: Dev outbox pipeline smoke test (POST /test/outbox -> outbox -> bullmq -> runner)
func TestPipelineDevOutboxSmokeE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	outboxBin := buildServiceBinary(t, "./cmd/outbox", "outbox")
	runnerBin := buildServiceBinary(t, "./cmd/runner", "runner")

	outboxLogs := startServiceProcess(t, outboxBin, "SERVER_MODE=false", "WORKER_QUEUE_NAME=outbox_test")
	runnerLogs := startServiceProcess(t, runnerBin, "SERVER_MODE=false", "WORKER_QUEUE_NAME=outbox_test")

	// Give listener a moment to attach LISTEN outbox_jobs.
	waitUntil(t, 10*time.Second, "outbox listener ready", func() (bool, error) {
		return strings.Contains(outboxLogs.String(), "Listening on"), nil
	})
	waitUntil(t, 10*time.Second, "runner worker ready", func() (bool, error) {
		return strings.Contains(runnerLogs.String(), "worker starting"), nil
	})

	startedAt := time.Now().Add(-1 * time.Second)
	resp, body := postJSON(t, env, "/test/outbox", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /test/outbox expected 200, got %d (body=%q)", resp.StatusCode, body)
	}

	ctx := context.Background()
	var jobID string
	waitUntil(t, 10*time.Second, "outbox_test job completed", func() (bool, error) {
		var status string
		var lastErr *string
		var completedAt *time.Time
		err := env.pool.QueryRow(ctx, `
			SELECT id::text, status, last_error, completed_at
			FROM outbox_jobs
			WHERE queue_name = 'outbox_test'
			  AND job_name = 'test_monitor_job'
			  AND created_at >= $1
			ORDER BY created_at DESC
			LIMIT 1`, startedAt,
		).Scan(&jobID, &status, &lastErr, &completedAt)
		if err != nil {
			return false, err
		}
		if status == "completed" && completedAt != nil && lastErr == nil {
			return true, nil
		}
		return false, nil
	})

	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM outbox_jobs WHERE id = $1`, jobID)
	})

	waitUntil(t, 10*time.Second, "runner completed test_monitor_job", func() (bool, error) {
		return strings.Contains(runnerLogs.String(), "test_monitor_job "+jobID+" completed"), nil
	})
}

// TC-E9: Outbox failure handling, stale lock reclaim, and max attempts
func TestPipelineOutboxRetryAndReclaimE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	outboxBin := buildServiceBinary(t, "./cmd/outbox", "outbox")
	outboxLogs := startServiceProcess(t, outboxBin, "SERVER_MODE=false", "WORKER_QUEUE_NAME=outbox_test")

	waitUntil(t, 10*time.Second, "outbox listener ready", func() (bool, error) {
		return strings.Contains(outboxLogs.String(), "Listening on"), nil
	})

	ctx := context.Background()
	var createdIDs []string
	t.Cleanup(func() {
		for _, id := range createdIDs {
			_, _ = env.pool.Exec(context.Background(), `DELETE FROM outbox_jobs WHERE id = $1`, id)
		}
	})

	// 1. Invalid monitor payload -> permanent failure (no retry)
	var badPayloadID string
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO outbox_jobs (queue_name, job_name, payload)
		VALUES ('monitor', 'monitor_job', '{"id": 12345}'::jsonb)
		RETURNING id::text`,
	).Scan(&badPayloadID); err != nil {
		t.Fatalf("insert bad payload job: %v", err)
	}
	createdIDs = append(createdIDs, badPayloadID)

	// 2. Monitor with interval_seconds < 30 -> permanent failure ("invalid interval")
	var badIntervalID string
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO outbox_jobs (queue_name, job_name, payload)
		VALUES ('monitor', 'monitor_job', '{"id":"01a2993f-e0fc-7b80-9087-942143bf3294","is_active":true,"interval_seconds":10}'::jsonb)
		RETURNING id::text`,
	).Scan(&badIntervalID); err != nil {
		t.Fatalf("insert bad interval job: %v", err)
	}
	createdIDs = append(createdIDs, badIntervalID)

	// 3. Stale lock reclaim (attempts=0) -> reclaimed, attempts=1, completed
	var staleReclaimID string
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO outbox_jobs (queue_name, job_name, payload, status, attempts, locked_at)
		VALUES ('outbox_test', 'test_monitor_job', '{"name":"reclaim"}'::jsonb, 'processing', 0, NOW() - INTERVAL '2 minutes')
		RETURNING id::text`,
	).Scan(&staleReclaimID); err != nil {
		t.Fatalf("insert stale reclaim job: %v", err)
	}
	createdIDs = append(createdIDs, staleReclaimID)

	// 4. Stale lock at attempts=4 -> reclaim increments to 5 -> failed with "max attempts exceeded"
	var maxAttemptsID string
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO outbox_jobs (queue_name, job_name, payload, status, attempts, locked_at)
		VALUES ('outbox_test', 'test_monitor_job', '{"name":"max-attempts"}'::jsonb, 'processing', 4, NOW() - INTERVAL '2 minutes')
		RETURNING id::text`,
	).Scan(&maxAttemptsID); err != nil {
		t.Fatalf("insert max attempts job: %v", err)
	}
	createdIDs = append(createdIDs, maxAttemptsID)

	// Trigger LISTEN/NOTIFY wake immediately by inserting a pending outbox_test job.
	var wakeID string
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO outbox_jobs (queue_name, job_name, payload)
		VALUES ('outbox_test', 'test_monitor_job', '{"name":"wake"}'::jsonb)
		RETURNING id::text`,
	).Scan(&wakeID); err != nil {
		t.Fatalf("insert wake job: %v", err)
	}
	createdIDs = append(createdIDs, wakeID)

	waitUntil(t, 10*time.Second, "outbox retry/reclaim jobs settled", func() (bool, error) {
		var s1, s2, s3, s4 string
		var e2, e4 *string
		var a3 int
		if err := env.pool.QueryRow(ctx, `SELECT status FROM outbox_jobs WHERE id = $1`, badPayloadID).Scan(&s1); err != nil {
			return false, err
		}
		if err := env.pool.QueryRow(ctx, `SELECT status, last_error FROM outbox_jobs WHERE id = $1`, badIntervalID).Scan(&s2, &e2); err != nil {
			return false, err
		}
		if err := env.pool.QueryRow(ctx, `SELECT status, attempts FROM outbox_jobs WHERE id = $1`, staleReclaimID).Scan(&s3, &a3); err != nil {
			return false, err
		}
		if err := env.pool.QueryRow(ctx, `SELECT status, last_error FROM outbox_jobs WHERE id = $1`, maxAttemptsID).Scan(&s4, &e4); err != nil {
			return false, err
		}
		if s1 != "failed" || s2 != "failed" || s3 != "completed" || s4 != "failed" {
			return false, nil
		}
		if e2 == nil || *e2 != "invalid interval" {
			return false, nil
		}
		if a3 != 1 {
			return false, nil
		}
		if e4 == nil || *e4 != "max attempts exceeded" {
			return false, nil
		}
		return true, nil
	})
}

// TC-E2..TC-E8: Full monitor pipeline (API -> outbox -> BullMQ -> runner -> check_results)
func TestPipelineMonitorExecutionE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	userID, token := signupAndLogin(t, env, "e2e-pipe")
	registerMonitorCleanup(t, env, userID)
	projectID := createTestProject(t, env, token, "Pipeline Project")

	outboxBin := buildServiceBinary(t, "./cmd/outbox", "outbox")
	runnerBin := buildServiceBinary(t, "./cmd/runner", "runner")

	outboxLogs := startServiceProcess(t, outboxBin, "SERVER_MODE=false", "WORKER_QUEUE_NAME=monitor")
	runnerLogs := startServiceProcess(t, runnerBin, "SERVER_MODE=false", "WORKER_QUEUE_NAME=monitor")

	waitUntil(t, 10*time.Second, "outbox listener ready", func() (bool, error) {
		return strings.Contains(outboxLogs.String(), "Listening on"), nil
	})
	waitUntil(t, 10*time.Second, "runner worker ready", func() (bool, error) {
		return strings.Contains(runnerLogs.String(), "worker starting"), nil
	})

	createMon := func(name, url string, expectedStatus, timeoutMs int) string {
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectID+"/monitors", token, map[string]any{
			"name":             name,
			"url":              url,
			"method":           "GET",
			"interval_seconds": 30,
			"timeout_ms":       timeoutMs,
			"expected_status":  expectedStatus,
			"headers":          map[string]string{"X-Test": "e2e"},
			"query_params":     map[string]string{"from": "e2e"},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create monitor %q expected 200, got %d (body=%q)", name, resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		id, _ := data["id"].(string)
		cleanupBullMQMonitor(t, env, id)
		return id
	}

	// Create all monitors up front so their 30s BullMQ repeat schedules run in parallel.
	monPassID := createMon("E2-pass", "https://example.com/", 200, 5000)
	monMismatchID := createMon("E3-mismatch", "https://example.com/", 201, 5000)
	monBlockedID := createMon("E7-blocked", "http://localhost/health", 200, 3000)
	monTimeoutID := createMon("E7-timeout", "https://httpbin.org/delay/5", 200, 500)
	monDNSID := createMon("E7-dns", "https://nonexistent.invalid.example/", 200, 3000)
	monTLSID := createMon("E7-tls", "https://expired.badssl.com/", 200, 5000)
	monSameHostRedirID := createMon("E8-same-redir", "https://httpbin.org/redirect/2", 200, 8000)
	monCrossHostRedirID := createMon("E8-cross-redir", "https://httpbin.org/redirect-to?url=https%3A%2F%2Fexample.com&status_code=302", 302, 8000)

	ctx := context.Background()
	allIDs := []string{
		monPassID, monMismatchID, monBlockedID, monTimeoutID,
		monDNSID, monTLSID, monSameHostRedirID, monCrossHostRedirID,
	}

	// Wait for outbox dispatcher to mark all monitor_job outbox rows completed.
	waitUntil(t, 15*time.Second, "all monitor outbox jobs completed", func() (bool, error) {
		var completed int
		err := env.pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM outbox_jobs
			WHERE queue_name = 'monitor' AND status = 'completed' AND payload->>'id' = ANY($1)`,
			allIDs,
		).Scan(&completed)
		return completed == len(allIDs), err
	})

	// Wait for runner to execute at least one check for each of the 8 monitors (~30s repeat interval).
	waitUntil(t, 50*time.Second, "check_results for all 8 monitors", func() (bool, error) {
		var distinctMonitors int
		err := env.pool.QueryRow(ctx, `
			SELECT COUNT(DISTINCT monitor_id) FROM check_results
			WHERE monitor_id = ANY($1)`,
			allIDs,
		).Scan(&distinctMonitors)
		return distinctMonitors == len(allIDs), err
	})

	type checkRow struct {
		statusCode     *int32
		responseTimeMs *int32
		success        bool
		errorMessage   *string
	}
	fetchLatest := func(monID string) checkRow {
		var r checkRow
		err := env.pool.QueryRow(ctx, `
			SELECT status_code, response_time_ms, success, error_message
			FROM check_results
			WHERE monitor_id = $1
			ORDER BY checked_at DESC
			LIMIT 1`, monID,
		).Scan(&r.statusCode, &r.responseTimeMs, &r.success, &r.errorMessage)
		if err != nil {
			t.Fatalf("fetch check_result for %s: %v", monID, err)
		}
		return r
	}

	t.Run("TC-E2 reachable target passes", func(t *testing.T) {
		r := fetchLatest(monPassID)
		if r.statusCode == nil || *r.statusCode != 200 || !r.success || r.errorMessage != nil || r.responseTimeMs == nil || *r.responseTimeMs < 0 {
			t.Fatalf("unexpected E2 result: %+v", r)
		}
	})

	t.Run("TC-E3 status mismatch marks failure", func(t *testing.T) {
		r := fetchLatest(monMismatchID)
		if r.statusCode == nil || *r.statusCode != 200 || r.success || r.errorMessage != nil {
			t.Fatalf("unexpected E3 result: %+v", r)
		}
	})

	t.Run("TC-E7 error categorization", func(t *testing.T) {
		cases := []struct {
			name    string
			monID   string
			wantErr string
		}{
			{name: "blocked loopback target", monID: monBlockedID, wantErr: "target not allowed"},
			{name: "request timed out", monID: monTimeoutID, wantErr: "request timed out"},
			{name: "dns lookup failed", monID: monDNSID, wantErr: "dns lookup failed"},
			{name: "tls certificate error", monID: monTLSID, wantErr: "tls certificate error"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := fetchLatest(tc.monID)
				if r.success || r.statusCode != nil || r.errorMessage == nil || *r.errorMessage != tc.wantErr {
					t.Fatalf("expected success=false status=nil err=%q, got success=%v status=%v err=%v",
						tc.wantErr, r.success, r.statusCode, r.errorMessage)
				}
			})
		}
	})

	t.Run("TC-E8 redirect policy", func(t *testing.T) {
		same := fetchLatest(monSameHostRedirID)
		if same.statusCode == nil || *same.statusCode != 200 || !same.success {
			t.Fatalf("same-host redirect expected 200/success, got %+v", same)
		}
		cross := fetchLatest(monCrossHostRedirID)
		if cross.statusCode == nil || *cross.statusCode != 302 || !cross.success {
			t.Fatalf("cross-host redirect expected 302/success, got %+v", cross)
		}
	})

	// TC-E4: Deactivating monitor removes scheduler & stops checks
	t.Run("TC-E4 deactivating monitor stops scheduling", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodPatch, "/projects/"+projectID+"/monitors/"+monPassID+"/status", token, map[string]any{
			"is_active": false,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("deactivate expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		waitUntil(t, 10*time.Second, "deactivation outbox completed", func() (bool, error) {
			var status string
			err := env.pool.QueryRow(ctx, `
				SELECT status FROM outbox_jobs
				WHERE queue_name = 'monitor' AND payload->>'id' = $1
				ORDER BY created_at DESC LIMIT 1`, monPassID,
			).Scan(&status)
			return status == "completed", err
		})
	})

	// TC-E5: Reactivating monitor resumes scheduling & produces a new check_result
	t.Run("TC-E5 reactivating monitor resumes scheduling", func(t *testing.T) {
		var countBefore int
		if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM check_results WHERE monitor_id = $1`, monPassID).Scan(&countBefore); err != nil {
			t.Fatalf("count before reactivate: %v", err)
		}

		resp, body := doAuthJSON(t, env, http.MethodPatch, "/projects/"+projectID+"/monitors/"+monPassID+"/status", token, map[string]any{
			"is_active": true,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("reactivate expected 200, got %d (body=%q)", resp.StatusCode, body)
		}

		waitUntil(t, 45*time.Second, "new check_result after reactivation", func() (bool, error) {
			var countAfter int
			err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM check_results WHERE monitor_id = $1`, monPassID).Scan(&countAfter)
			return countAfter > countBefore, err
		})
	})

	// TC-E6: Suspended monitor removes scheduler via outbox sync
	t.Run("TC-E6 suspended monitor removes scheduler", func(t *testing.T) {
		if _, err := env.pool.Exec(ctx, `
			UPDATE monitors SET suspended_at = NOW(), suspended_reason = 'abuse'
			WHERE id = $1`, monPassID,
		); err != nil {
			t.Fatalf("suspend monitor: %v", err)
		}

		payload, _ := json.Marshal(map[string]any{
			"id":               monPassID,
			"is_active":        true,
			"interval_seconds": 30,
			"suspended_at":     time.Now().UTC(),
		})
		var suspendJobID string
		if err := env.pool.QueryRow(ctx, `
			INSERT INTO outbox_jobs (queue_name, job_name, payload)
			VALUES ('monitor', 'monitor_job', $1)
			RETURNING id::text`, payload,
		).Scan(&suspendJobID); err != nil {
			t.Fatalf("enqueue suspend outbox job: %v", err)
		}

		waitUntil(t, 10*time.Second, "suspend outbox job completed", func() (bool, error) {
			var status string
			err := env.pool.QueryRow(ctx, `SELECT status FROM outbox_jobs WHERE id = $1`, suspendJobID).Scan(&status)
			return status == "completed", err
		})
	})
}
