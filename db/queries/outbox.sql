-- name: EnqueueOutboxJob :one
INSERT INTO outbox_jobs (
    queue_name,
    job_name,
    payload
)
VALUES ($1, $2, $3)
RETURNING id, queue_name, job_name, payload, status, created_at;

-- name: GetOutboxJobByID :one
SELECT id, queue_name, job_name, payload, status, created_at
FROM outbox_jobs
WHERE id = $1
LIMIT 1;

-- name: GetPendingOutboxJobs :many
SELECT *
FROM outbox_jobs
WHERE status = 'pending'
AND available_at <= NOW()
ORDER BY created_at ASC
FOR UPDATE SKIP LOCKED;