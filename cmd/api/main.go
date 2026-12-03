package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/JuszJo/api-reliability/internal/auth"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}

	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}

	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	queries := database.New(pool)
	AuthRoute := auth.NewRouteContext(queries, jwtSecret, 24*time.Hour)

	mux := http.NewServeMux()
	auth.RegisterRoutes(mux, AuthRoute)

	log.Println("Server listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
