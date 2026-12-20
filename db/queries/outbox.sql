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

-- name: MarkOutboxJobProcessing :one
UPDATE outbox_jobs
SET
    status = 'processing',
    locked_at = NOW()
WHERE id = $1
  AND status = 'pending'
RETURNING *;

-- name: MarkOutboxJobCompleted :one
UPDATE outbox_jobs
SET
    status = 'completed',
    completed_at = NOW(),
    locked_at = NULL,
    last_error = NULL
WHERE id = $1
  AND status = 'processing'
RETURNING *;

-- name: RescheduleOutboxJobRetry :one
UPDATE outbox_jobs
SET
    status = 'pending',
    attempts = attempts + 1,
    last_error = $2,
    available_at = $3,
    locked_at = NULL
WHERE id = $1
  AND status = 'processing'
RETURNING *;

-- name: MarkOutboxJobFailed :one
UPDATE outbox_jobs
SET
    status = 'failed',
    attempts = attempts + 1,
    last_error = $2,
    locked_at = NULL
WHERE id = $1
  AND status = 'processing'
RETURNING *;

-- name: ClaimPendingOutboxJobs :many
UPDATE outbox_jobs
SET status = 'processing',
    locked_at = NOW()
WHERE id IN (
    SELECT id
    FROM outbox_jobs
    WHERE status = 'pending'
      AND available_at <= NOW()
    ORDER BY created_at ASC
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: ReclaimStaleOutboxJobs :many
UPDATE outbox_jobs
SET status = 'pending', locked_at = NULL, attempts = attempts + 1
WHERE id IN (
    SELECT id
    FROM outbox_jobs
    WHERE status = 'processing'
      AND locked_at <= NOW() - INTERVAL '1 minute'
    FOR UPDATE SKIP LOCKED
)
RETURNING id;