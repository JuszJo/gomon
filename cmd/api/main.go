package main

import (
	"context"
	"log"
	"net/http"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/router"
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

	mux := http.NewServeMux()

	router.RegisterRoutes(mux, EnvConfigLoader, queries)

	log.Println("Server listening on :8080")

	return http.ListenAndServe(":8080", mux)
}
