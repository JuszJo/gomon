package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/middleware"
	"github.com/JuszJo/api-reliability/internal/routes"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	_ = godotenv.Load()

	envConfig := config.New()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	// Listen for SIGINT and SIGTERM.
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	poolCfg, err := pgxpool.ParseConfig(envConfig.DatabaseURL)

	if err != nil {
		return err
	}

	if envConfig.PGProvider == "supabase" {
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	queries := database.New(pool)

	mux := http.NewServeMux()

	requestLogger := middleware.RequestLogger(logger)
	recovererMiddleware := middleware.Recoverer(logger)

	cors := middleware.CORSMiddleware(middleware.CORSConfig{
		AllowedOrigins: []string{"*"},
		MaxAgeSeconds:  600,
	})

	handler := recovererMiddleware(requestLogger(cors(mux)))

	srv := &http.Server{
		Addr:    ":8080",
		Handler: handler,
	}

	routes.RegisterRoutes(mux, envConfig, queries, pool)

	serverErr := make(chan error, 1)

	go func() {
		logger.Info("Server listening", "addr", srv.Addr)

		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("Shutdown signal received")

	case err := <-serverErr:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("Graceful shutdown failed", "error", err)

		if closeErr := srv.Close(); closeErr != nil {
			logger.Error("Force close failed", "error", closeErr)
		}

		return err
	}

	logger.Info("Server stopped gracefully")

	return nil
}
