-- name: EnqueueOutboxJob :one
INSERT INTO outbox_jobs (
    queue_name,
    job_name,
    payload
)
VALUES ($1, $2, $3)
RETURNING id, queue_name, job_name, payload, status, created_at;