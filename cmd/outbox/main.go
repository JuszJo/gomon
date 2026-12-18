package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/cmd/outbox/dispatcher"
	"github.com/JuszJo/api-reliability/cmd/outbox/listener"
	"github.com/JuszJo/api-reliability/cmd/outbox/queue"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/taskforcesh/bullmq-go/postgresbackend"
)

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	_ = godotenv.Load()

	envConfig := config.New()

	poolCfg, err := pgxpool.ParseConfig(envConfig.DatabaseURL)

	if err != nil {
		log.Fatal(err)
	}

	if envConfig.PGProvider == "supabase" {
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)

	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	queries := database.New(pool)

	cfg, err := pgxpool.ParseConfig(envConfig.DatabaseURL)

	if err != nil {
		log.Fatal(err)
	}

	if envConfig.PGProvider == "supabase" {
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}

	cfg.ConnConfig.RuntimeParams["search_path"] = "bullmq"

	bullPool, err := pgxpool.NewWithConfig(ctx, cfg)

	if err != nil {
		log.Fatal(err)
	}

	defer bullPool.Close()

	queueManager := queue.NewManager(postgresbackend.Options{
		Pool: bullPool,
	})
	defer queueManager.Close()

	var server *http.Server

	if envConfig.ServerMode == "true" {
		mux := http.NewServeMux()

		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("ok"))
		})

		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("ok"))
		})

		server = &http.Server{
			Addr:    ":3000",
			Handler: mux,
		}

		go func() {
			if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("server listen: %v", err)
			}
		}()
	}

	var wg sync.WaitGroup

	wake := make(chan struct{}, 1)

	wg.Add(1)
	go func() {
		defer wg.Done()
		listener.WithRetry(ctx, envConfig.DatabaseListenerURL, envConfig.ListenerTable, wake)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		dispatcher.Start(ctx, pool, queries, queueManager, wake)
	}()

	<-ctx.Done()

	log.Println("Shutdown signal received")

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	if server != nil {
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("server shutdown: %v", err)
		}
	}

	done := make(chan struct{})

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		log.Println("Shutdown completed successfully")

	case <-shutdownCtx.Done():
		log.Println("Shutdown timed out")
	}
}
