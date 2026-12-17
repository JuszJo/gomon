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

-- name: MarkTestOutboxJobProcessing :one
UPDATE test_outbox_jobs
SET
    status = 'processing',
    locked_at = NOW()
WHERE id = $1
  AND status = 'pending'
RETURNING *;

-- name: MarkTestOutboxJobCompleted :one
UPDATE test_outbox_jobs
SET
    status = 'completed',
    completed_at = NOW(),
    locked_at = NULL,
    last_error = NULL
WHERE id = $1
  AND status = 'processing'
RETURNING *;

-- name: RescheduleTestOutboxJobRetry :one
UPDATE test_outbox_jobs
SET
    status = 'pending',
    attempts = attempts + 1,
    last_error = $2,
    available_at = $3,
    locked_at = NULL
WHERE id = $1
  AND status = 'processing'
RETURNING *;

-- name: MarkTestOutboxJobFailed :one
UPDATE test_outbox_jobs
SET
    status = 'failed',
    attempts = attempts + 1,
    last_error = $2,
    locked_at = NULL
WHERE id = $1
  AND status = 'processing'
RETURNING *;