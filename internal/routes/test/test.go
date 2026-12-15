package test

import (
	"encoding/json"
	"net/http"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/httpx"
	"github.com/JuszJo/api-reliability/internal/response"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func RegisterRoutes(mux *http.ServeMux, r_ctx *routeContext) {
	mux.HandleFunc("POST /test/outbox", r_ctx.HandleInsertTestOutbox)
}

type routeContext struct {
	queries   *database.Queries
	jwtSecret string
	pool      *pgxpool.Pool
}

func NewRouteContext(queries *database.Queries, jwtSecret string, pool *pgxpool.Pool) *routeContext {
	return &routeContext{queries: queries, jwtSecret: jwtSecret, pool: pool}
}

func (r_ctx *routeContext) HandleInsertTestOutbox(w http.ResponseWriter, r *http.Request) {
	tx, err := r_ctx.pool.BeginTx(r.Context(), pgx.TxOptions{})

	if err != nil {
		response.WriteJSONError(w, http.StatusBadRequest, "test error")

		return
	}

	defer func() { _ = tx.Rollback(r.Context()) }()

	qtx := r_ctx.queries.WithTx(tx)

	payload, _ := json.Marshal(map[string]string{
		"name": "joshua",
	})

	_, err = qtx.EnqueueTestOutboxJob(r.Context(), database.EnqueueTestOutboxJobParams{
		QueueName: "outbox_test",
		JobName:   "test_monitor_job",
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

	response.WriteJSONDataResponseSuccess(w, http.StatusOK, map[string]string{"message": "success"})
}
