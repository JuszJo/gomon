package main

import (
	"context"
	"errors"
	"log"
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

	backend := postgresbackend.New(postgresbackend.Options{
		Pool: bullPool,
	})

	queueWorker, err := worker.New(backend, envConfig.WorkerQueueName, queries)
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

	if err := queueWorker.Close(); err != nil {
		log.Printf("Worker cleanup error: %v", err)
	}

	log.Println("Worker shutdown completed")
}
