package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/dispatcher"
	"github.com/JuszJo/api-reliability/internal/listener"
	"github.com/joho/godotenv"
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

	var wg sync.WaitGroup

	wake := make(chan struct{}, 1)

	wg.Add(1)
	go func() {
		defer wg.Done()
		listener.WithRetry(ctx, envConfig.DatabaseURL, wake)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		dispatcher.Start(ctx, wake)
	}()

	<-ctx.Done()

	log.Println("Shutdown signal received")

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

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
