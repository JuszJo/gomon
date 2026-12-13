package dispatcher

import (
	"context"
	"log"
)

func Start(ctx context.Context, wake <-chan struct{}) {
	for {
		select {
		case <-wake:
			log.Println("Dispatcher woken")

			// TODO: Fetch and process pending jobs.

		case <-ctx.Done():
			log.Println("Dispatcher shutting down")
			return
		}
	}
}
