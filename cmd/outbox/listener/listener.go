package listener

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
)

// default
var LISTENER_TABLE = "outbox_jobs"

func WithRetry(ctx context.Context, dsn string, listenerTable string, wake chan<- struct{}) {
	backoff := 1 * time.Second
	maxBackoff := 30 * time.Second

	LISTENER_TABLE = listenerTable

	for {
		if ctx.Err() != nil {
			return
		}

		err := listen(ctx, dsn, func() {
			backoff = 1 * time.Second
		}, wake)

		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			log.Println("Listener shutting down")
			return
		}

		log.Printf("Listenner disconnected (%v), Retrying in %v...", err, backoff)

		timer := time.NewTimer(backoff)

		select {
		case <-ctx.Done():
			log.Println("Listener shutting down")
			timer.Stop()
			return
		case <-timer.C:
		}

		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func listen(ctx context.Context, dsn string, cb func(), wake chan<- struct{}) error {
	conn, err := pgx.Connect(ctx, dsn)

	if err != nil {
		log.Println(err)
		return err
	}

	defer func() {
		shutdown_ctx, timout_ctx_cancel_func := context.WithTimeout(context.Background(), time.Second*5)
		defer timout_ctx_cancel_func()

		_ = conn.Close(shutdown_ctx)
	}()

	if _, err = conn.Exec(ctx, fmt.Sprintf("LISTEN %s", LISTENER_TABLE)); err != nil {
		log.Printf("Failed to listen %v\n", err)

		return err
	}

	cb()
	log.Printf("Listening on %s...\n", LISTENER_TABLE)

	// TODO: run manually lookup for pending jobs here incase of connection drops

	for {
		notification, err := conn.WaitForNotification(ctx)

		if err != nil {
			return err
		}

		log.Printf("Notification received, %s %d %s", notification.Channel, notification.PID, notification.Payload)

		select {
		case wake <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
