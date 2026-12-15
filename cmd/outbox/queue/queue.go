package queue

import (
	"fmt"
	"sync"

	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/postgresbackend"
)

type Manager struct {
	backend bullmq.BackendFactory
	mu      sync.Mutex
	queues  map[string]*bullmq.Queue
}

func NewManager(options postgresbackend.Options) *Manager {
	return &Manager{
		backend: postgresbackend.New(options),
		queues:  make(map[string]*bullmq.Queue),
	}
}

func (manager *Manager) Get(queueName string) (*bullmq.Queue, error) {
	if queueName == "" {
		return nil, fmt.Errorf("queue name cannot be empty")
	}

	manager.mu.Lock()
	defer manager.mu.Unlock()

	if existingQueue, exists := manager.queues[queueName]; exists {
		return existingQueue, nil
	}

	newQueue, err := bullmq.NewQueue(
		queueName,
		&bullmq.QueueOptions{
			Backend: manager.backend,
		},
	)
	if err != nil {
		return nil, err
	}

	manager.queues[queueName] = newQueue

	return newQueue, nil
}

func (manager *Manager) Close() {
	manager.mu.Lock()
	defer manager.mu.Unlock()

	for _, queue := range manager.queues {
		queue.Close()
	}

	manager.queues = make(map[string]*bullmq.Queue)
}
