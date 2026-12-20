package monitor

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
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

type setMonitorStatusBody struct {
	IsActive *bool `json:"is_active"`
}

var methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}

func (b createMonitorRequestBody) validate() error {
	if b.Name == "" {
		return &httpx.HTTPError{Status: 400, Message: "specify a monitor name"}
	}

	if b.Url == "" {
		return &httpx.HTTPError{Status: 400, Message: "specify a url"}
	}

	if _, err := url.Parse(b.Url); err != nil {
		return &httpx.HTTPError{Status: 400, Message: "invalid url"}
	}

	if b.Method == "" {
		return &httpx.HTTPError{Status: 400, Message: "specify a request method"}
	}

	validMethod := false

	for _, v := range methods {
		if b.Method == v {
			validMethod = true
		}
	}

	if !validMethod {
		return &httpx.HTTPError{Status: 400, Message: "invalid method"}
	}

	if b.IntervalSeconds == 0 {
		return &httpx.HTTPError{Status: 400, Message: "interval seconds must be more than 0"}
	}

	if b.IntervalSeconds < 30 {
		return &httpx.HTTPError{Status: 400, Message: "interval seconds must be at least 30 seconds"}
	}

	if b.TimeoutMs == 0 {
		return &httpx.HTTPError{Status: 400, Message: "timeout must be more than 0"}
	}

	if http.StatusText(int(b.ExpectedStatus)) == "" {
		return &httpx.HTTPError{Status: 400, Message: "invalid expected status"}
	}

	// if b.Headers == nil {
	// 	return &httpx.HTTPError{Status: 400, Message: "specify a header object"}
	// }

	// if b.QueryParams == nil {
	// 	return &httpx.HTTPError{Status: 400, Message: "specify a query params object"}
	// }

	// if b.Method == "" {
	// 	return &httpx.HTTPError{Status: 400, Message: "specify a request method"}
	// }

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

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteJSONError(w, http.StatusBadRequest, "invalid json")

		return
	}

	if err := body.validate(); err != nil {
		httpx.HandleError(w, err)
		return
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
		BodyContentType: pgtype.Text{String: body.BodyContentType, Valid: true},
	})

	if err != nil {
		httpx.HandleError(w, err)

		return
	}

	payload, _ := json.Marshal(monitor)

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

	payload, _ := json.Marshal(result)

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
