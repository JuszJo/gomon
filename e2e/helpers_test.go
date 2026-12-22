//go:build e2e

package e2e

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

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
