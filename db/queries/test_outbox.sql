-- name: EnqueueTestOutboxJob :one
INSERT INTO test_outbox_jobs (
    queue_name,
    job_name,
    payload
)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetTestOutboxJobByID :one
SELECT *
FROM test_outbox_jobs
WHERE id = $1
LIMIT 1;

-- name: GetPendingTestOutboxJobs :many
SELECT *
FROM test_outbox_jobs
WHERE status = 'pending'
AND available_at <= NOW()
ORDER BY created_at ASC
FOR UPDATE SKIP LOCKED;