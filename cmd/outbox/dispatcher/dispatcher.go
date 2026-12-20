package dispatcher

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/JuszJo/api-reliability/cmd/outbox/queue"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/routes/monitor"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/taskforcesh/bullmq-go"
)

const (
	batchSize    = 20
	pollInterval = 30 * time.Second
	retryDelay   = 5 * time.Second
	dbTimeout    = 5 * time.Second
	maxAttempts  = 5
)

func Start(ctx context.Context, pool *pgxpool.Pool, queries *database.Queries, queueManager *queue.Manager, wake <-chan struct{}) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-wake:
			log.Println("Dispatcher woken")
			drain(ctx, queries, queueManager)

		case <-ticker.C:
			drain(ctx, queries, queueManager)

		case <-ctx.Done():
			log.Println("Dispatcher shutting down")
			return
		}
	}
}

// drain reclaims stale jobs, then keeps claiming batches until the queue is empty.
func drain(ctx context.Context, queries *database.Queries, queueManager *queue.Manager) {
	reclaimed, err := queries.ReclaimStaleOutboxJobs(ctx)
	if err != nil {
		log.Printf("Error reclaiming stale outbox jobs: %v\n", err)
	} else if len(reclaimed) > 0 {
		log.Printf("Reclaimed %d stale outbox jobs\n", len(reclaimed))
	}

	for {
		if ctx.Err() != nil {
			return
		}

		jobs, err := queries.ClaimPendingOutboxJobs(ctx, batchSize)
		if err != nil {
			log.Printf("Error claiming outbox jobs: %v\n", err)
			return
		}

		for _, job := range jobs {
			handleJob(ctx, queries, queueManager, job)
		}

		// Short batch means the queue is (nearly) empty, so stop until the next wake/tick.
		if len(jobs) < batchSize {
			return
		}
	}
}

// handleJob receives a job that is already claimed (status = processing).
func handleJob(ctx context.Context, queries *database.Queries, queueManager *queue.Manager, job database.OutboxJob) {
	// Reclaim increments attempts, so a job that keeps crashing the worker
	// can arrive here already over the limit.
	if job.Attempts >= maxAttempts {
		fail(ctx, queries, job, errors.New("max attempts exceeded"))
		return
	}

	bullQueue, err := queueManager.Get(job.QueueName)
	if err != nil {
		log.Printf("Error getting %v queue: %v\n", job.QueueName, err)
		reschedule(ctx, queries, job, err)
		return
	}

	if job.QueueName != "monitor" {
		otherQueue(ctx, queries, bullQueue, job)
		return
	}

	monitorQueue(ctx, queries, bullQueue, job)
}

func monitorQueue(ctx context.Context, queries *database.Queries, bullQueue *bullmq.Queue, job database.OutboxJob) {
	var m monitor.MonitorSync

	if err := json.Unmarshal(job.Payload, &m); err != nil {
		log.Printf("Error decoding monitor job %v: %v\n", job.ID, err)
		fail(ctx, queries, job, err)
		return
	}

	if !m.IsActive || m.SuspendedAt.Valid {
		if _, err := bullQueue.RemoveJobScheduler(ctx, m.ID.String()); err != nil {
			reschedule(ctx, queries, job, err)
			return
		}

		log.Printf("Removed job scheduler %v", job.ID)
		complete(ctx, queries, job)
		return
	}

	// A zero interval would make BullMQ schedule in a tight loop.
	if m.IntervalSeconds < 30 {
		fail(ctx, queries, job, errors.New("invalid interval"))
		return
	}

	log.Println("Adding job(s) to bullmq...")

	bullJob, err := bullQueue.UpsertJobScheduler(
		ctx,
		m.ID.String(),
		bullmq.RepeatOptions{
			Every: int64(m.IntervalSeconds) * 1000,
		},
		&bullmq.JobTemplate{
			Name: job.JobName,
			Data: map[string]any{"id": m.ID},
			Opts: nil,
		},
	)
	if err != nil {
		reschedule(ctx, queries, job, err)
		return
	}

	log.Printf("Job added to queue, Id: %v", bullJob.ID)
	complete(ctx, queries, job)
}

func otherQueue(ctx context.Context, queries *database.Queries, bullQueue *bullmq.Queue, job database.OutboxJob) {
	log.Println("Adding job(s) to bullmq...")

	bullJob, err := bullQueue.Add(ctx, job.JobName, job.Payload, &bullmq.JobOptions{JobID: job.ID.String()})
	if err != nil {
		reschedule(ctx, queries, job, err)
		return
	}

	log.Printf("Job added to queue, Id: %v\n", bullJob.ID)
	complete(ctx, queries, job)
}

// reschedule retries a claimed job, or fails it if this was its last allowed attempt.
func reschedule(ctx context.Context, queries *database.Queries, job database.OutboxJob, cause error) {
	// job.Attempts is the number of failures before this try, so this failure makes it +1.
	if job.Attempts+1 >= maxAttempts {
		fail(ctx, queries, job, cause)
		return
	}

	retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()

	_, err := queries.RescheduleOutboxJobRetry(retryCtx, database.RescheduleOutboxJobRetryParams{
		ID:          job.ID,
		LastError:   pgtype.Text{String: cause.Error(), Valid: true},
		AvailableAt: pgtype.Timestamptz{Time: time.Now().Add(retryDelay), Valid: true},
	})
	if err != nil {
		log.Printf("Failed to reschedule outbox job %v (cause: %v): %v\n", job.ID, cause, err)
	}
}

// fail permanently marks a job as failed. It will not be retried.
func fail(ctx context.Context, queries *database.Queries, job database.OutboxJob, cause error) {
	failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()

	_, err := queries.MarkOutboxJobFailed(failCtx, database.MarkOutboxJobFailedParams{
		ID:        job.ID,
		LastError: pgtype.Text{String: cause.Error(), Valid: true},
	})
	if err != nil {
		log.Printf("Failed to mark outbox job %v as failed (cause: %v): %v\n", job.ID, cause, err)
		return
	}

	log.Printf("ALERT: outbox job %v (queue %v) marked failed after %d attempts: %v\n",
		job.ID, job.QueueName, job.Attempts, cause)
}

func complete(ctx context.Context, queries *database.Queries, job database.OutboxJob) {
	doneCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()

	if _, err := queries.MarkOutboxJobCompleted(doneCtx, job.ID); err != nil {
		log.Printf("Error marking outbox %v as completed: %v\n", job.ID, err)
		return
	}

	log.Printf("Outbox job %v marked as completed\n", job.ID)
}
