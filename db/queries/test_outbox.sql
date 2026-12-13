-- name: EnqueueTestOutboxJob :one
INSERT INTO test_outbox_jobs (
    job_name,
    payload
)
VALUES ($1, $2)
RETURNING *;