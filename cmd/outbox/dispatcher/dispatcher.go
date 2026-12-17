package dispatcher

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/JuszJo/api-reliability/cmd/outbox/queue"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/taskforcesh/bullmq-go"
)

func Start(ctx context.Context, pool *pgxpool.Pool, queries *database.Queries, queueManager *queue.Manager, wake <-chan struct{}) {
	for {
		select {
		case <-wake:
			log.Println("Dispatcher woken")

			testJobs, err := queries.GetPendingTestOutboxJobs(ctx)

			if err != nil {
				log.Print(err)
				continue
			}

			bullQueue, err := queueManager.Get("outbox_test")

			if err != nil {
				log.Print(err)
				continue
			}

			log.Println("Adding job(s) to bullmq...")

			for _, job := range testJobs {
				claimed, err := queries.MarkTestOutboxJobProcessing(ctx, job.ID)
				if errors.Is(err, pgx.ErrNoRows) {
					continue // already claimed/moved by another worker
				}
				if err != nil {
					log.Print("Could not mark test outbox jobs for processing ", err)
					continue
				}

				bullJob, err := bullQueue.Add(ctx, claimed.JobName, claimed.Payload, &bullmq.JobOptions{JobID: job.ID.String()})

				if err != nil {
					_, _ = queries.RescheduleOutboxJobRetry(ctx, database.RescheduleOutboxJobRetryParams{
						ID:          claimed.ID,
						LastError:   pgtype.Text{String: err.Error(), Valid: true},
						AvailableAt: pgtype.Timestamptz{Time: time.Now().Add(5 * time.Second), Valid: true},
					})
					continue
				}

				log.Printf("Job added to queue, Id: %v", bullJob.ID)
			}

		case <-ctx.Done():
			log.Println("Dispatcher shutting down")
			return
		}
	}
}
