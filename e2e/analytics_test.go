//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TC-S1..TC-S3: Monitor Analytics Endpoints (stats, series, uptime timeline)
func TestMonitorAnalyticsE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	userID, token := signupAndLogin(t, env, "e2e-analytics")
	registerMonitorCleanup(t, env, userID)

	projectID := createTestProject(t, env, token, "Analytics Project")

	// Create two monitors:
	// 1. monEmptyID: zero check_results (tests empty points=[], previous=null, no_data timeline)
	// 2. monSeededID: seeded check_results across current & previous windows
	createMon := func(name string) string {
		p := validMonitorPayload()
		p["name"] = name
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects/"+projectID+"/monitors", token, p)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create monitor %q expected 200, got %d (body=%q)", name, resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		id, _ := data["id"].(string)
		return id
	}

	monEmptyID := createMon("Analytics Empty")
	monSeededID := createMon("Analytics Seeded")

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)

	// Seed check_results for monSeededID:
	// - Current 1h window (secs=3600):
	//   * Bucket A (~10m ago): 2 passed (100ms, 200ms) -> "up"
	//   * Bucket B (~20m ago): 1 passed (150ms), 1 failed (500ms) -> "degraded"
	//   * Bucket C (~30m ago): 2 failed (300ms, 400ms) -> "down"
	// - Previous 1h window (between 2h and 1h ago, e.g. ~90m ago):
	//   * 2 checks (1 passed 120ms, 1 failed 240ms) -> populates `previous` for ?secs=3600,
	//     and all 8 checks fall within the default 24h window.
	type seedRow struct {
		offset time.Duration
		status *int
		ms     int
		ok     bool
		errMsg *string
	}
	s200, s500, s502 := 200, 500, 502
	errTimeout := "request timed out"
	seeds := []seedRow{
		{offset: -10*time.Minute + 5*time.Second, status: &s200, ms: 100, ok: true},
		{offset: -10*time.Minute + 15*time.Second, status: &s200, ms: 200, ok: true},
		{offset: -20*time.Minute + 5*time.Second, status: &s200, ms: 150, ok: true},
		{offset: -20*time.Minute + 15*time.Second, status: &s500, ms: 500, ok: false},
		{offset: -30*time.Minute + 5*time.Second, status: &s502, ms: 300, ok: false},
		{offset: -30*time.Minute + 15*time.Second, status: nil, ms: 400, ok: false, errMsg: &errTimeout},
		{offset: -90*time.Minute + 5*time.Second, status: &s200, ms: 120, ok: true},
		{offset: -90*time.Minute + 15*time.Second, status: &s500, ms: 240, ok: false},
	}

	for _, s := range seeds {
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO check_results (monitor_id, checked_at, status_code, response_time_ms, success, error_message)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			monSeededID, now.Add(s.offset), s.status, s.ms, s.ok, s.errMsg,
		); err != nil {
			t.Fatalf("seed check_result: %v", err)
		}
	}

	// TC-S1: Monitor stats
	t.Run("TC-S1 monitor stats", func(t *testing.T) {
		// Default window (86400s) on empty monitor -> previous is null, total_checks=0
		resp, body := doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monEmptyID+"/stats", token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("empty stats expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		if data["window_secs"] != float64(86400) {
			t.Fatalf("expected window_secs=86400, got %v", data["window_secs"])
		}
		if data["previous"] != nil {
			t.Fatalf("expected previous=nil for empty monitor, got %v", data["previous"])
		}
		emptyStats, ok := data["stats"].(map[string]any)
		if !ok || emptyStats["total_checks"] != float64(0) {
			t.Fatalf("expected total_checks=0, got %+v", data["stats"])
		}

		// Default 24h window on seeded monitor -> all 8 checks in current window, previous=nil
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/stats", token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("default seeded stats expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data = decodeEnvelopeData(t, body)
		if data["window_secs"] != float64(86400) {
			t.Fatalf("expected window_secs=86400, got %v", data["window_secs"])
		}
		if data["previous"] != nil {
			t.Fatalf("expected previous=nil in 24h window, got %v", data["previous"])
		}
		stats24h := data["stats"].(map[string]any)
		if stats24h["total_checks"] != float64(8) || stats24h["passed_checks"] != float64(4) || stats24h["failed_checks"] != float64(4) {
			t.Fatalf("unexpected 24h counts: %+v", stats24h)
		}
		for _, k := range []string{"uptime_pct", "avg_response_ms", "min_response_ms", "max_response_ms", "p50_ms", "p95_ms", "p99_ms", "last_status_code", "last_success", "last_checked_at", "last_response_time_ms"} {
			if _, exists := stats24h[k]; !exists {
				t.Fatalf("missing stats key %q in %+v", k, stats24h)
			}
		}

		// Custom ?secs=3600 -> 6 checks in current window, 2 checks in previous window
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/stats?secs=3600", token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("1h seeded stats expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data = decodeEnvelopeData(t, body)
		if data["window_secs"] != float64(3600) {
			t.Fatalf("expected window_secs=3600, got %v", data["window_secs"])
		}
		stats1h := data["stats"].(map[string]any)
		if stats1h["total_checks"] != float64(6) || stats1h["passed_checks"] != float64(3) || stats1h["failed_checks"] != float64(3) {
			t.Fatalf("unexpected 1h counts: %+v", stats1h)
		}
		prev1h, ok := data["previous"].(map[string]any)
		if !ok || prev1h == nil {
			t.Fatalf("expected non-null previous for ?secs=3600, got %v", data["previous"])
		}
		if prev1h["total_checks"] != float64(2) || prev1h["passed_checks"] != float64(1) || prev1h["failed_checks"] != float64(1) {
			t.Fatalf("unexpected previous 1h counts: %+v", prev1h)
		}

		// Invalid secs -> 400 "invalid secs"
		for _, badSecs := range []string{"59", "2592001", "abc"} {
			resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/stats?secs="+badSecs, token, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("stats ?secs=%s expected 400, got %d (body=%q)", badSecs, resp.StatusCode, body)
			}
			if errMsg := decodeErrorField(t, body); errMsg != "invalid secs" {
				t.Fatalf("expected %q, got %q", "invalid secs", errMsg)
			}
		}
	})

	// TC-S2: Monitor series
	t.Run("TC-S2 monitor series", func(t *testing.T) {
		// Empty monitor returns points=[] (never null) and bucket_secs=900 for default 86400s
		resp, body := doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monEmptyID+"/series", token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("empty series expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		var rawEmpty struct {
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &rawEmpty); err != nil {
			t.Fatalf("decode raw series: %v", err)
		}
		var emptyData struct {
			WindowSecs int               `json:"window_secs"`
			BucketSecs int               `json:"bucket_secs"`
			Points     []json.RawMessage `json:"points"`
		}
		if err := json.Unmarshal(rawEmpty.Data, &emptyData); err != nil {
			t.Fatalf("decode empty series data: %v", err)
		}
		if emptyData.WindowSecs != 86400 || emptyData.BucketSecs != 900 {
			t.Fatalf("expected window=86400 bucket=900, got %+v", emptyData)
		}
		if emptyData.Points == nil || len(emptyData.Points) != 0 {
			t.Fatalf("expected non-nil empty points array [], got %v", emptyData.Points)
		}

		// Seeded monitor with ?secs=3600 -> bucket_secs=60, non-empty points with expected keys
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/series?secs=3600", token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("1h seeded series expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		if data["window_secs"] != float64(3600) || data["bucket_secs"] != float64(60) {
			t.Fatalf("expected window=3600 bucket=60, got window=%v bucket=%v", data["window_secs"], data["bucket_secs"])
		}
		pts, ok := data["points"].([]any)
		if !ok || len(pts) != 3 {
			t.Fatalf("expected 3 series points in 1h window, got %v", data["points"])
		}
		firstPt, ok := pts[0].(map[string]any)
		if !ok {
			t.Fatalf("expected point object, got %T", pts[0])
		}
		for _, k := range []string{"bucket", "checks", "passed", "avg_ms", "p95_ms"} {
			if _, exists := firstPt[k]; !exists {
				t.Fatalf("missing point key %q in %+v", k, firstPt)
			}
		}

		// Invalid secs -> 400
		for _, badSecs := range []string{"59", "2592001", "notanint"} {
			resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/series?secs="+badSecs, token, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("series ?secs=%s expected 400, got %d (body=%q)", badSecs, resp.StatusCode, body)
			}
			if errMsg := decodeErrorField(t, body); errMsg != "invalid secs" {
				t.Fatalf("expected %q, got %q", "invalid secs", errMsg)
			}
		}
	})

	// TC-S3: Monitor uptime timeline
	t.Run("TC-S3 monitor uptime timeline", func(t *testing.T) {
		// Seeded monitor with ?secs=3600 -> 60 buckets of 60s each, containing up, down, degraded, and no_data
		resp, body := doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/uptime?secs=3600", token, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("1h uptime expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		if data["window_secs"] != float64(3600) {
			t.Fatalf("expected window_secs=3600, got %v", data["window_secs"])
		}
		if data["bucket_interval_seconds"] != float64(60) {
			t.Fatalf("expected bucket_interval_seconds=60, got %v", data["bucket_interval_seconds"])
		}
		timeline, ok := data["timeline"].([]any)
		if !ok || len(timeline) != 60 {
			t.Fatalf("expected 60 timeline buckets, got len=%d", len(timeline))
		}

		statusCounts := map[string]int{}
		for _, item := range timeline {
			entry, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("expected timeline entry object, got %T", item)
			}
			for _, k := range []string{"interval_start", "bucket_interval_seconds", "status"} {
				if _, exists := entry[k]; !exists {
					t.Fatalf("missing timeline key %q in %+v", k, entry)
				}
			}
			st, _ := entry["status"].(string)
			statusCounts[st]++
		}
		for _, wantStatus := range []string{"up", "down", "degraded", "no_data"} {
			if statusCounts[wantStatus] == 0 {
				t.Fatalf("expected at least one %q bucket in timeline, got counts=%+v", wantStatus, statusCounts)
			}
		}

		// Invalid secs -> 400
		for _, badSecs := range []string{"59", "2592001", "xyz"} {
			resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+projectID+"/monitors/"+monSeededID+"/uptime?secs="+badSecs, token, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("uptime ?secs=%s expected 400, got %d (body=%q)", badSecs, resp.StatusCode, body)
			}
			if errMsg := decodeErrorField(t, body); errMsg != "invalid secs" {
				t.Fatalf("expected %q, got %q", "invalid secs", errMsg)
			}
		}
	})
}
