package worker

import (
	"context"
	"log"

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

func New(backend bullmq.BackendFactory, queueName string, queries *database.Queries, userAgent string) (*Worker, error) {
	QueueName = queueName

	monitorWorker, err := bullmq.NewWorker(
		QueueName,
		func(ctx context.Context, job *bullmq.Job) (any, error) {
			if QueueName == "outbox_test" {
				_, err := processOutboxTestCheck(job)

				if err != nil {
					log.Print(err)
					return nil, err
				}

				log.Printf("%v %v completed", job.Name, job.ID)

				return nil, nil
			} else {
				log.Printf("Processing monitor job %v", job.ID)
				_, err := processMonitorCheck(ctx, job, queries, userAgent)

				if err != nil {
					log.Print(err)
					return nil, err
				}

				log.Printf("Monitor job %v completed", job.ID)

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
