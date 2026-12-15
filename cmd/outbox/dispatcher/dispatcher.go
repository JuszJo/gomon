package dispatcher

import (
	"context"
	"log"

	"github.com/JuszJo/api-reliability/cmd/outbox/queue"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Start(ctx context.Context, pool *pgxpool.Pool, queries *database.Queries, queueManager *queue.Manager, wake <-chan struct{}) {
	for {
		select {
		case <-wake:
			log.Println("Dispatcher woken")

			_, err := queries.GetPendingTestOutboxJobs(ctx)

			if err != nil {
				log.Print(err)
				continue
			}

			bullQueue, err := queueManager.Get("outbox_test")

			if err != nil {
				log.Print(err)
				continue
			}

			log.Println("Adding job to bullmq...")

			job, err := bullQueue.Add(ctx, "outbox_test_job", map[string]any{"name": "joshua"}, nil)

			if err != nil {
				log.Printf("bullQueue.Add failed: %v", err)
				continue
			}

			log.Printf("Job added with id %v", job.ID)

			// TODO: Fetch and process pending jobs.

		case <-ctx.Done():
			log.Println("Dispatcher shutting down")
			return
		}
	}
}
