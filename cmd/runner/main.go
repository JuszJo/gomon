package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/cmd/runner/worker"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/taskforcesh/bullmq-go/postgresbackend"
)

func main() {
	signalCtx, stop := signal.NotifyContext(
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

	pool, err := pgxpool.NewWithConfig(signalCtx, poolCfg)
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

	bullPool, err := pgxpool.NewWithConfig(signalCtx, cfg)

	if err != nil {
		log.Fatal(err)
	}

	defer bullPool.Close()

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
			if err := server.ListenAndServe(); err != nil && errors.Is(err, http.ErrServerClosed) {
				log.Printf("server listen: %v", err)
			}
		}()
	}

	backend := postgresbackend.New(postgresbackend.Options{
		Pool: bullPool,
	})

	queueWorker, err := worker.New(backend, envConfig.WorkerQueueName, queries, envConfig.UserAgent)
	if err != nil {
		log.Fatal(err)
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	go func() {
		<-signalCtx.Done()

		log.Println("Shutdown signal received")

		shutdownTimer := time.AfterFunc(30*time.Second, cancelRun)
		defer shutdownTimer.Stop()

		if err := queueWorker.Close(); err != nil {
			log.Printf("Worker shutdown error: %v", err)
		}
	}()

	log.Printf("Queue: (%v), worker starting...\n", envConfig.WorkerQueueName)

	err = queueWorker.Run(runCtx)
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("Worker stopped with error: %v", err)
	}

	if server != nil {
		srvCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := server.Shutdown(srvCtx); err != nil {
			log.Printf("server shutdown error: %v", err)
		}
		cancel()
	}

	if err := queueWorker.Close(); err != nil {
		log.Printf("Worker cleanup error: %v", err)
	}

	log.Println("Worker shutdown completed")
}
