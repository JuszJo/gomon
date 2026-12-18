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

-- name: GetMonitorStats :one
WITH windowed AS (
    SELECT
        cr.status_code,
        cr.success,
        cr.checked_at,
        cr.response_time_ms,
        cr.error_message
    FROM check_results AS cr
    WHERE cr.monitor_id = $1
      AND cr.checked_at >= now() - make_interval(secs => $2)
),
latest AS (
    SELECT
        cr.status_code AS last_status_code,
        cr.success AS last_success,
        cr.checked_at AS last_checked_at,
        cr.response_time_ms AS last_response_time_ms,
        cr.error_message AS last_error_message
    FROM check_results AS cr
    WHERE cr.monitor_id = $1
    ORDER BY cr.checked_at DESC
    LIMIT 1
),
summary AS (
    SELECT
        COUNT(*) AS total_checks,
        COUNT(*) FILTER (WHERE success) AS passed_checks,
        COUNT(*) FILTER (WHERE NOT success) AS failed_checks,

        ROUND(
            (
                COUNT(*) FILTER (WHERE success)::numeric
                / NULLIF(COUNT(*), 0)
            ) * 100,
            2
        ) AS uptime_pct,

        AVG(response_time_ms)::numeric(10, 2) AS avg_response_ms,
        MIN(response_time_ms) AS min_response_ms,
        MAX(response_time_ms) AS max_response_ms,

        PERCENTILE_CONT(0.50)
            WITHIN GROUP (ORDER BY response_time_ms)::float8 AS p50_ms,

        PERCENTILE_CONT(0.95)
            WITHIN GROUP (ORDER BY response_time_ms)::float8 AS p95_ms,

        PERCENTILE_CONT(0.99)
            WITHIN GROUP (ORDER BY response_time_ms)::float8 AS p99_ms

    FROM windowed
)
SELECT
    l.last_success,
    l.last_status_code,
    l.last_checked_at,
    l.last_response_time_ms,
    l.last_error_message,

    s.total_checks,
    s.passed_checks,
    s.failed_checks,
    s.uptime_pct,
    s.avg_response_ms,
    s.min_response_ms,
    s.max_response_ms,
    s.p50_ms,
    s.p95_ms,
    s.p99_ms

FROM summary AS s
LEFT JOIN latest AS l ON TRUE;