package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/middleware"
	"github.com/JuszJo/api-reliability/internal/routes"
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

	EnvConfigLoader := config.New([]config.Env{
		{Name: config.EnvDatabaseURL},
		{Name: config.EnvJWTSecret},
	})

	dsn := EnvConfigLoader.MustGetEnv(config.EnvDatabaseURL)

	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	queries := database.New(pool)

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	mux := http.NewServeMux()

	requestLogger := middleware.RequestLogger(logger)
	recovererMiddleware := middleware.Recoverer(logger)

	handler := recovererMiddleware(requestLogger(mux))

	srv := &http.Server{
		Addr:    ":8080",
		Handler: handler,
	}

	routes.RegisterRoutes(mux, EnvConfigLoader, queries)

	log.Println("Server listening on :8080")

	return srv.ListenAndServe()

	// return http.ListenAndServe(":8080", mux)
}
