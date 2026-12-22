//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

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

// TC-M1..TC-M6, TC-M8, TC-M9: Monitor CRUD, validation, ownership, and status toggle
func TestMonitorsCRUDE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	userAID, tokenA := signupAndLogin(t, env, "e2e-mon-a")
	registerMonitorCleanup(t, env, userAID)

	userBID, tokenB := signupAndLogin(t, env, "e2e-mon-b")
	registerMonitorCleanup(t, env, userBID)

	projectAID := createTestProject(t, env, tokenA, "Monitor Project A")
	projectA2ID := createTestProject(t, env, tokenA, "Monitor Project A2")
	projectBID := createTestProject(t, env, tokenB, "Monitor Project B")

	var getMonitorID, headMonitorID string

	// TC-M1: Create valid monitor (GET & HEAD) + atomic outbox_jobs row
	t.Run("TC-M1 create valid GET and HEAD monitors", func(t *testing.T) {
		ctx := context.Background()

		// GET monitor
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, validMonitorPayload())
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create GET monitor expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		getMonitorID, _ = data["id"].(string)
		if getMonitorID == "" {
			t.Fatalf("expected non-empty monitor id, got %+v", data)
		}
		if data["is_active"] != true {
			t.Fatalf("expected is_active=true, got %v", data["is_active"])
		}
		if data["deleted_at"] != nil {
			t.Fatalf("expected deleted_at=nil, got %v", data["deleted_at"])
		}

		// Verify atomic outbox_jobs row
		var jobName, queueName string
		var payloadBytes []byte
		err := env.pool.QueryRow(ctx, `
			SELECT queue_name, job_name, payload
			FROM outbox_jobs
			WHERE queue_name = 'monitor' AND payload->>'id' = $1
			ORDER BY created_at DESC
			LIMIT 1`, getMonitorID,
		).Scan(&queueName, &jobName, &payloadBytes)
		if err != nil {
			t.Fatalf("expected outbox_jobs row for monitor %s: %v", getMonitorID, err)
		}
		if queueName != "monitor" || jobName != "monitor_job" {
			t.Fatalf("unexpected outbox job queue/name: %s/%s", queueName, jobName)
		}
		var outboxPayload map[string]any
		if err := json.Unmarshal(payloadBytes, &outboxPayload); err != nil {
			t.Fatalf("unmarshal outbox payload: %v", err)
		}
		if outboxPayload["id"] != getMonitorID || outboxPayload["is_active"] != true || outboxPayload["interval_seconds"] != float64(60) {
			t.Fatalf("unexpected outbox payload: %+v", outboxPayload)
		}
		if _, hasSuspended := outboxPayload["suspended_at"]; !hasSuspended {
			t.Fatalf("expected suspended_at key in outbox payload: %+v", outboxPayload)
		}

		// HEAD monitor
		headPayload := map[string]any{
			"name":             "HEAD Check",
			"url":              "http://example.com:80/ping",
			"method":           "HEAD",
			"interval_seconds": 30,
			"timeout_ms":       2000,
			"expected_status":  204,
		}
		resp, body = doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, headPayload)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create HEAD monitor expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		headData := decodeEnvelopeData(t, body)
		headMonitorID, _ = headData["id"].(string)
		if headMonitorID == "" || headData["method"] != "HEAD" {
			t.Fatalf("unexpected HEAD monitor response: %+v", headData)
		}
	})

	// TC-M2: Unknown JSON field rejected
	t.Run("TC-M2 unknown JSON field rejected", func(t *testing.T) {
		p := validMonitorPayload()
		p["foo"] = "bar"
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, p)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
		}
		if decodeErrorField(t, body) == "" {
			t.Fatalf("expected error message, got %q", body)
		}
	})

	// TC-M3: URL validation rejections
	t.Run("TC-M3 URL validation rejections", func(t *testing.T) {
		urls := []struct {
			name string
			url  string
		}{
			{name: "ftp scheme", url: "ftp://example.com/file"},
			{name: "javascript scheme", url: "javascript:alert(1)"},
			{name: "missing host", url: "https:///path"},
			{name: "url too long", url: "https://example.com/" + strings.Repeat("a", 2040)},
			{name: "embedded userinfo", url: "https://user:pass@example.com/"},
			{name: "non-80-443 port", url: "https://example.com:8080/health"},
			{name: "ipv4 loopback", url: "http://127.0.0.1/health"},
			{name: "ipv4 public", url: "http://8.8.8.8/"},
			{name: "ipv6 loopback", url: "http://[::1]/health"},
		}

		for _, tc := range urls {
			t.Run(tc.name, func(t *testing.T) {
				p := validMonitorPayload()
				p["url"] = tc.url
				resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, p)
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
				}
				if decodeErrorField(t, body) == "" {
					t.Fatalf("expected error message, got %q", body)
				}
			})
		}
	})

	// TC-M4: Field boundary & method rejections
	t.Run("TC-M4 field boundary and method rejections", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(map[string]any)
		}{
			{name: "empty name", mutate: func(m map[string]any) { m["name"] = "   " }},
			{name: "name over 100 runes", mutate: func(m map[string]any) { m["name"] = strings.Repeat("a", 101) }},
			{name: "method POST", mutate: func(m map[string]any) { m["method"] = "POST" }},
			{name: "method PUT", mutate: func(m map[string]any) { m["method"] = "PUT" }},
			{name: "method PATCH", mutate: func(m map[string]any) { m["method"] = "PATCH" }},
			{name: "method DELETE", mutate: func(m map[string]any) { m["method"] = "DELETE" }},
			{name: "interval below 30", mutate: func(m map[string]any) { m["interval_seconds"] = 29 }},
			{name: "interval above 86400", mutate: func(m map[string]any) { m["interval_seconds"] = 86401 }},
			{name: "timeout 0", mutate: func(m map[string]any) { m["timeout_ms"] = 0 }},
			{name: "timeout above 30000", mutate: func(m map[string]any) { m["timeout_ms"] = 30001 }},
			{name: "timeout >= interval*1000", mutate: func(m map[string]any) { m["interval_seconds"] = 30; m["timeout_ms"] = 30000 }},
			{name: "expected_status below 100", mutate: func(m map[string]any) { m["expected_status"] = 99 }},
			{name: "expected_status above 599", mutate: func(m map[string]any) { m["expected_status"] = 600 }},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := validMonitorPayload()
				tc.mutate(p)
				resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, p)
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
				}
				if decodeErrorField(t, body) == "" {
					t.Fatalf("expected error message, got %q", body)
				}
			})
		}
	})

	// TC-M5: Header & query param validation
	t.Run("TC-M5 header and query param validation", func(t *testing.T) {
		manyHeaders := map[string]string{}
		for i := 0; i < 21; i++ {
			manyHeaders[fmt.Sprintf("X-H-%d", i)] = "v"
		}

		cases := []struct {
			name   string
			mutate func(map[string]any)
		}{
			{name: "too many headers (>20)", mutate: func(m map[string]any) { m["headers"] = manyHeaders }},
			{name: "invalid header name with underscore", mutate: func(m map[string]any) { m["headers"] = map[string]string{"Bad_Header": "1"} }},
			{name: "invalid header name with space", mutate: func(m map[string]any) { m["headers"] = map[string]string{"Bad Header": "1"} }},
			{name: "blocked header Host", mutate: func(m map[string]any) { m["headers"] = map[string]string{"Host": "evil.com"} }},
			{name: "blocked header Content-Length", mutate: func(m map[string]any) { m["headers"] = map[string]string{"Content-Length": "10"} }},
			{name: "blocked header Content-Type", mutate: func(m map[string]any) { m["headers"] = map[string]string{"Content-Type": "text/plain"} }},
			{name: "blocked header X-Forwarded-For", mutate: func(m map[string]any) { m["headers"] = map[string]string{"x-forwarded-for": "1.2.3.4"} }},
			{name: "blocked header Via", mutate: func(m map[string]any) { m["headers"] = map[string]string{"Via": "proxy"} }},
			{name: "header value newline injection", mutate: func(m map[string]any) { m["headers"] = map[string]string{"X-Test": "a\r\nb"} }},
			{name: "header value null byte", mutate: func(m map[string]any) { m["headers"] = map[string]string{"X-Test": "a\x00b"} }},
			{name: "headers exceed 8192 bytes", mutate: func(m map[string]any) { m["headers"] = map[string]string{"X-Big": strings.Repeat("x", 8200)} }},
			{name: "query_params exceed 4096 bytes", mutate: func(m map[string]any) { m["query_params"] = map[string]string{"q": strings.Repeat("y", 4100)} }},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := validMonitorPayload()
				tc.mutate(p)
				resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, p)
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
				}
				if decodeErrorField(t, body) == "" {
					t.Fatalf("expected error message, got %q", body)
				}
			})
		}
	})

	// TC-M6: Body rules for GET/HEAD
	t.Run("TC-M6 body rules for GET and HEAD", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(map[string]any)
		}{
			{
				name: "GET with non-null body",
				mutate: func(m map[string]any) {
					m["method"] = "GET"
					m["body"] = map[string]any{"k": "v"}
					m["body_content_type"] = "application/json"
				},
			},
			{
				name: "HEAD with non-null body",
				mutate: func(m map[string]any) {
					m["method"] = "HEAD"
					m["body"] = map[string]any{"k": "v"}
					m["body_content_type"] = "application/json"
				},
			},
			{
				name: "body_content_type without body",
				mutate: func(m map[string]any) {
					m["body_content_type"] = "application/json"
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := validMonitorPayload()
				tc.mutate(p)
				resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectAID+"/monitors", tokenA, p)
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
				}
				if decodeErrorField(t, body) == "" {
					t.Fatalf("expected error message, got %q", body)
				}
			})
		}
	})

	// TC-M8: List & get monitors + ownership isolation
	t.Run("TC-M8 list and get monitors plus ownership isolation", func(t *testing.T) {
		// List monitors ordered by created_at DESC
		resp, body := doAuthJSON(t, env, http.MethodGet, "/projects/"+projectAID+"/monitors", tokenA, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET monitors expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		var listEnv struct {
			Message string           `json:"message"`
			Data    []map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &listEnv); err != nil {
			t.Fatalf("decode monitors list: %v", err)
		}
		if len(listEnv.Data) != 2 {
			t.Fatalf("expected 2 monitors, got %d", len(listEnv.Data))
		}
		if listEnv.Data[0]["id"] != headMonitorID || listEnv.Data[1]["id"] != getMonitorID {
			t.Fatalf("expected created_at DESC order [%s, %s], got [%v, %v]",
				headMonitorID, getMonitorID, listEnv.Data[0]["id"], listEnv.Data[1]["id"])
		}

		// Get single monitor (returns data.monitor and data.stats)
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectAID+"/monitors/"+getMonitorID, tokenA, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET single monitor expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		detail := decodeEnvelopeData(t, body)
		monObj, ok := detail["monitor"].(map[string]any)
		if !ok || monObj["id"] != getMonitorID {
			t.Fatalf("expected data.monitor.id=%s, got %v", getMonitorID, detail["monitor"])
		}
		if _, ok := detail["stats"].(map[string]any); !ok {
			t.Fatalf("expected data.stats object, got %T", detail["stats"])
		}

		// Cross-user projectId -> 400 invalid project id
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectBID+"/monitors", tokenA, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("cross-user list expected 400, got %d (body=%q)", resp.StatusCode, body)
		}
		if errMsg := decodeErrorField(t, body); errMsg != "invalid project id" {
			t.Fatalf("expected %q, got %q", "invalid project id", errMsg)
		}

		// Valid owned projectId + another project's monitorId -> 404 Not Found
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectA2ID+"/monitors/"+getMonitorID, tokenA, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("wrong project monitorId expected 404, got %d (body=%q)", resp.StatusCode, body)
		}
	})

	// TC-M9: Toggle monitor active status
	t.Run("TC-M9 toggle monitor active status", func(t *testing.T) {
		ctx := context.Background()

		// Missing/null is_active -> 400
		resp, body := doAuthJSON(t, env, http.MethodPatch, "/projects/"+projectAID+"/monitors/"+getMonitorID+"/status", tokenA, map[string]any{})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("missing is_active expected 400, got %d (body=%q)", resp.StatusCode, body)
		}

		for _, targetActive := range []bool{false, true} {
			var beforeOutbox int
			if err := env.pool.QueryRow(ctx,
				`SELECT COUNT(*) FROM outbox_jobs WHERE queue_name = 'monitor' AND payload->>'id' = $1`,
				getMonitorID,
			).Scan(&beforeOutbox); err != nil {
				t.Fatalf("count outbox before toggle: %v", err)
			}

			resp, body = doAuthJSON(t, env, http.MethodPatch, "/projects/"+projectAID+"/monitors/"+getMonitorID+"/status", tokenA, map[string]any{
				"is_active": targetActive,
			})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("toggle is_active=%v expected 200, got %d (body=%q)", targetActive, resp.StatusCode, body)
			}
			data := decodeEnvelopeData(t, body)
			if data["is_active"] != targetActive {
				t.Fatalf("expected is_active=%v, got %v", targetActive, data["is_active"])
			}

			var afterOutbox int
			if err := env.pool.QueryRow(ctx,
				`SELECT COUNT(*) FROM outbox_jobs WHERE queue_name = 'monitor' AND payload->>'id' = $1`,
				getMonitorID,
			).Scan(&afterOutbox); err != nil {
				t.Fatalf("count outbox after toggle: %v", err)
			}
			if afterOutbox != beforeOutbox+1 {
				t.Fatalf("expected 1 new outbox job (before=%d, after=%d)", beforeOutbox, afterOutbox)
			}

			var jobName string
			var payloadBytes []byte
			if err := env.pool.QueryRow(ctx, `
				SELECT job_name, payload FROM outbox_jobs
				WHERE queue_name = 'monitor' AND payload->>'id' = $1
				ORDER BY created_at DESC LIMIT 1`,
				getMonitorID,
			).Scan(&jobName, &payloadBytes); err != nil {
				t.Fatalf("fetch latest outbox job: %v", err)
			}
			var outboxPayload map[string]any
			_ = json.Unmarshal(payloadBytes, &outboxPayload)
			if jobName != "monitor_job" || outboxPayload["is_active"] != targetActive {
				t.Fatalf("unexpected outbox job on toggle: jobName=%s payload=%+v", jobName, outboxPayload)
			}
		}
	})
}

// TC-M7: Per-project monitor limit (10) and transaction atomicity on failure
func TestMonitorPerProjectLimitE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	userID, token := signupAndLogin(t, env, "e2e-mon-limit")
	registerMonitorCleanup(t, env, userID)

	projectID := createTestProject(t, env, token, "Limit Project")
	ctx := context.Background()

	for i := 1; i <= 10; i++ {
		p := validMonitorPayload()
		p["name"] = fmt.Sprintf("Limit Monitor %d", i)
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectID+"/monitors", token, p)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("monitor #%d expected 200, got %d (body=%q)", i, resp.StatusCode, body)
		}
	}

	var outboxBefore int
	if err := env.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM outbox_jobs
		WHERE queue_name = 'monitor'
		  AND payload->>'id' IN (SELECT id::text FROM monitors WHERE project_id = $1)`,
		projectID,
	).Scan(&outboxBefore); err != nil {
		t.Fatalf("count outbox before 11th monitor: %v", err)
	}
	if outboxBefore != 10 {
		t.Fatalf("expected 10 outbox jobs for 10 monitors, got %d", outboxBefore)
	}

	p11 := validMonitorPayload()
	p11["name"] = "Limit Monitor 11"
	resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectID+"/monitors", token, p11)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("11th monitor expected 403, got %d (body=%q)", resp.StatusCode, body)
	}
	if errMsg := decodeErrorField(t, body); errMsg != "monitor limit reached" {
		t.Fatalf("expected error %q, got %q", "monitor limit reached", errMsg)
	}

	var monCount, outboxAfter int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM monitors WHERE project_id = $1`, projectID).Scan(&monCount); err != nil {
		t.Fatalf("count monitors: %v", err)
	}
	if err := env.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM outbox_jobs
		WHERE queue_name = 'monitor'
		  AND payload->>'id' IN (SELECT id::text FROM monitors WHERE project_id = $1)`,
		projectID,
	).Scan(&outboxAfter); err != nil {
		t.Fatalf("count outbox after 11th monitor: %v", err)
	}
	if monCount != 10 || outboxAfter != 10 {
		t.Fatalf("atomicity check failed: monCount=%d outboxAfter=%d", monCount, outboxAfter)
	}
}
