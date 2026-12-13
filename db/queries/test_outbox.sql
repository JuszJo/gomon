-- name: EnqueueTestOutboxJob :one
INSERT INTO test_outbox_jobs (
    job_name,
    payload
)
VALUES ($1, $2)
RETURNING *;

-- name: GetTestOutboxJobByID :one
SELECT *
FROM test_outbox_jobs
WHERE id = $1
LIMIT 1;