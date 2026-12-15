package worker

import (
	"context"
	"log"

	bullmq "github.com/taskforcesh/bullmq-go"
)

const (
	QueueName  = "outbox_test"
	WorkerName = "worker_test"
)

type Worker struct {
	worker *bullmq.Worker
}

func New(backend bullmq.BackendFactory) (*Worker, error) {
	monitorWorker, err := bullmq.NewWorker(
		QueueName,
		processOutboxTestCheck,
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
