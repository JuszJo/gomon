package worker

import (
	"context"
	"log"
	"uuid"

	"github.com/JuszJo/api-reliability/internal/database"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// default
var QueueName = "monitor"

const (
	WorkerName = "worker"
)

type Worker struct {
	worker *bullmq.Worker
}

func New(backend bullmq.BackendFactory, queueName string, queries *database.Queries) (*Worker, error) {
	QueueName = queueName

	monitorWorker, err := bullmq.NewWorker(
		QueueName,
		func(ctx context.Context, job *bullmq.Job) (any, error) {
			if QueueName == "outbox_test" {
				_, err := processOutboxTestCheck(job)

				if err != nil {
					return nil, err
				}

				jobId, _ := uuid.Parse(job.ID)

				_, err = queries.MarkOutboxJobCompleted(ctx, jobId)

				if err != nil {
					log.Printf("Error marking test outbox %v as completed", job.ID)
				}

				log.Printf("Test Outbox job %v completed", job.ID)

				return nil, nil
			} else {
				_, err := processMonitorCheck(ctx, job, queries)

				if err != nil {
					return nil, err
				}

				jobId, _ := uuid.Parse(job.ID)

				_, err = queries.MarkOutboxJobCompleted(ctx, jobId)

				if err != nil {
					log.Printf("Error marking outbox %v as completed", job.ID)
				}

				log.Printf("Outbox job %v marked as completed", job.ID)

				return nil, nil
			}
		},
		&bullmq.WorkerOptions{
			Backend:     backend,
			Name:        WorkerName,
			Concurrency: 10,

			OnError: func(err error) {
				// TODO: save unrecoverable errors for analysis
				log.Printf("Worker background error: %v", err)
			},
		},
	)
	if err != nil {
		return nil, err
	}

	return &Worker{
		worker: monitorWorker,
	}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	return w.worker.Run(ctx)
}

func (w *Worker) Close() error {
	return w.worker.Close()
}
