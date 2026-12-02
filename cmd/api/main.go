package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/JuszJo/api-reliability/internal/auth"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}

	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	queries := database.New(pool)
	authHandler := auth.NewHandler(queries)

	mux := http.NewServeMux()
	auth.RegisterRoutes(mux, authHandler)

	log.Println("Server listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
