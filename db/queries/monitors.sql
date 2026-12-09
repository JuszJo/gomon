-- name: CreateMonitor :one
INSERT INTO monitors (project_id, name, url, method, interval_seconds, timeout_ms, expected_status, headers, query_params, body, body_content_type) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
)
RETURNING *;

-- name: GetMonitor :one
SELECT * FROM monitors
WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL;

-- name: ListMonitorsByProject :many
SELECT * FROM monitors
WHERE project_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC;

-- name: UpdateMonitor :one
UPDATE monitors
SET name              = $3,
    url               = $4,
    method            = $5,
    interval_seconds  = $6,
    timeout_ms        = $7,
    expected_status   = $8,
    headers           = $9,
    query_params      = $10,
    body              = $11,
    body_content_type = $12
WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL
RETURNING *;

-- name: SetMonitorActive :one
UPDATE monitors
SET is_active = $3
WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteMonitor :execrows
UPDATE monitors
SET deleted_at = now(), is_active = false
WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL;

-- name: ListDueMonitors :many
SELECT m.*, p.base_url, p.default_headers
FROM monitors m
JOIN projects p ON p.id = m.project_id
WHERE m.is_active
  AND m.deleted_at IS NULL
  AND m.next_run_at <= now()
ORDER BY m.next_run_at
LIMIT $1;

-- name: ScheduleNextRun :exec
UPDATE monitors
SET next_run_at = now() + (interval_seconds * interval '1 second')
WHERE id = $1;