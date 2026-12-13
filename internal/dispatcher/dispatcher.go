package dispatcher

import (
	"context"
	"log"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Start(ctx context.Context, pool *pgxpool.Pool, queries *database.Queries, wake <-chan struct{}) {
	for {
		select {
		case <-wake:
			log.Println("Dispatcher woken")

			_, err := queries.GetPendingTestOutboxJobs(ctx)

			if err != nil {
				log.Print(err)
				continue
			}

			// TODO: Fetch and process pending jobs.

		case <-ctx.Done():
			log.Println("Dispatcher shutting down")
			return
		}
	}
}
