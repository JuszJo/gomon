package dispatcher

import (
	"context"
	"encoding/json"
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

			testJobs, err := queries.GetPendingOutboxJobs(ctx)

			if err != nil {
				log.Print(err)
				continue
			}

			for _, job := range testJobs {
				bullQueue, err := queueManager.Get(job.QueueName)

				if err != nil {
					log.Printf("Error getting %v queue\n", job.QueueName)
					log.Println(err)
					continue
				}

				if job.QueueName == "monitor" {
					var m database.Monitor

					if err := json.Unmarshal(job.Payload, &m); err != nil {
						log.Printf("Error decoding monitor job %v", err)
						continue
					}

					if !m.IsActive {
						claimed, err := queries.MarkOutboxJobProcessing(ctx, job.ID)
						if errors.Is(err, pgx.ErrNoRows) {
							continue // already claimed/moved by another worker
						}

						if err != nil {
							log.Print("Could not mark outbox jobs for processing ", err)
							continue
						}

						if _, rErr := bullQueue.RemoveJobScheduler(ctx, m.ID.String()); rErr != nil {
							retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
							_, retryErr := queries.RescheduleOutboxJobRetry(retryCtx, database.RescheduleOutboxJobRetryParams{
								ID:          claimed.ID,
								LastError:   pgtype.Text{String: rErr.Error(), Valid: true},
								AvailableAt: pgtype.Timestamptz{Time: time.Now().Add(5 * time.Second), Valid: true},
							})
							cancel()

							if retryErr != nil {
								log.Printf("Failed to reschedule outbox job %v (enqueue err: %v): %v\n", claimed.ID, rErr, retryErr)
							}
						} else {
							log.Printf("Removed job scheduler %v", claimed.ID)

							doneCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
							_, err = queries.MarkOutboxJobCompleted(doneCtx, claimed.ID)
							cancel()

							if err != nil {
								log.Printf("Error marking outbox %v as completed: %v\n", claimed.ID, err)
								continue
							}

							log.Printf("Outbox job %v marked as completed\n", claimed.ID)

						}

						continue
					} else {
						log.Println("Adding job(s) to bullmq...")

						claimed, err := queries.MarkOutboxJobProcessing(ctx, job.ID)
						if errors.Is(err, pgx.ErrNoRows) {
							continue // already claimed/moved by another worker
						}
						if err != nil {
							log.Print("Could not mark test outbox jobs for processing ", err)
							continue
						}

						bullJob, err := bullQueue.UpsertJobScheduler(
							ctx,
							m.ID.String(),
							bullmq.RepeatOptions{
								Every: int64(m.IntervalSeconds) * 1000,
							},
							&bullmq.JobTemplate{
								Name: claimed.JobName,
								Data: claimed.Payload,
								Opts: &bullmq.JobOptions{
									Attempts: new(int64(claimed.Attempts)),
								},
							},
						)

						if err != nil {
							retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
							_, retryErr := queries.RescheduleOutboxJobRetry(retryCtx, database.RescheduleOutboxJobRetryParams{
								ID:          claimed.ID,
								LastError:   pgtype.Text{String: err.Error(), Valid: true},
								AvailableAt: pgtype.Timestamptz{Time: time.Now().Add(5 * time.Second), Valid: true},
							})
							cancel()

							if retryErr != nil {
								log.Printf("Failed to reschedule outbox job %v (enqueue err: %v): %v\n", claimed.ID, err, retryErr)
							}
						} else {
							log.Printf("Job added to queue, Id: %v", bullJob.ID)

							doneCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
							_, err = queries.MarkOutboxJobCompleted(doneCtx, claimed.ID)
							cancel()

							if err != nil {
								log.Printf("Error marking outbox %v as completed: %v\n", claimed.ID, err)
								continue
							}

							log.Printf("Outbox job %v marked as completed\n", claimed.ID)
						}
					}
				} else {
					otherQueue(ctx, queries, bullQueue, job)
				}
			}

		case <-ctx.Done():
			log.Println("Dispatcher shutting down")
			return
		}
	}
}

func otherQueue(ctx context.Context, queries *database.Queries, bullQueue *bullmq.Queue, job database.OutboxJob) {
	log.Println("Adding job(s) to bullmq...")

	claimed, err := queries.MarkOutboxJobProcessing(ctx, job.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		log.Print("Could not mark test outbox jobs for processing ", err)
		return
	}

	bullJob, err := bullQueue.Add(ctx, claimed.JobName, claimed.Payload, &bullmq.JobOptions{JobID: job.ID.String()})

	if err != nil {
		retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, rErr := queries.RescheduleOutboxJobRetry(retryCtx, database.RescheduleOutboxJobRetryParams{
			ID:          claimed.ID,
			LastError:   pgtype.Text{String: err.Error(), Valid: true},
			AvailableAt: pgtype.Timestamptz{Time: time.Now().Add(5 * time.Second), Valid: true},
		})
		cancel()

		if rErr != nil {
			log.Printf("Failed to reschedule outbox job %v (enqueue err: %v): %v\n", claimed.ID, err, rErr)
		}
		return
	} else {
		doneCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, err = queries.MarkOutboxJobCompleted(doneCtx, claimed.ID)
		cancel()

		if err != nil {
			log.Printf("Error marking outbox %v as completed: %v\n", claimed.ID, err)
			return
		}

		log.Printf("Job added to queue, Id: %v\n", bullJob.ID)
	}
}
