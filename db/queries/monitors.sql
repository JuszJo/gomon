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

-- name: LockProject :exec
SELECT id FROM projects WHERE id = $1 FOR UPDATE;

-- name: CountProjectMonitors :one
SELECT count(*) FROM monitors
WHERE project_id = $1 AND deleted_at IS NULL;

-- name: GetMonitorForCheck :one
SELECT * FROM monitors
WHERE id = $1
  AND deleted_at IS NULL
  AND is_active
  AND suspended_at IS NULL;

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

        COALESCE(PERCENTILE_CONT(0.50) WITHIN GROUP (ORDER BY response_time_ms), 0)::float8 AS p50_ms,

        COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY response_time_ms), 0)::float8 AS p95_ms,

        COALESCE(PERCENTILE_CONT(0.99) WITHIN GROUP (ORDER BY response_time_ms), 0)::float8 AS p99_ms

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

-- name: GetMonitorPreviousStats :one
SELECT
    COUNT(*) AS total_checks,
    COUNT(*) FILTER (WHERE success) AS passed_checks,
    COUNT(*) FILTER (WHERE NOT success) AS failed_checks,
    ROUND(
        (COUNT(*) FILTER (WHERE success)::numeric / NULLIF(COUNT(*), 0)) * 100,
        2
    ) AS uptime_pct,
    AVG(response_time_ms)::numeric(10, 2) AS avg_response_ms,
    MIN(response_time_ms) AS min_response_ms,
    MAX(response_time_ms) AS max_response_ms,
    COALESCE(PERCENTILE_CONT(0.50) WITHIN GROUP (ORDER BY response_time_ms), 0)::float8 AS p50_ms,
    COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY response_time_ms), 0)::float8 AS p95_ms,
    COALESCE(PERCENTILE_CONT(0.99) WITHIN GROUP (ORDER BY response_time_ms), 0)::float8 AS p99_ms
FROM check_results
WHERE monitor_id = sqlc.arg(monitor_id)
  AND checked_at >= now() - make_interval(secs => sqlc.arg(secs)::float8 * 2)
  AND checked_at <  now() - make_interval(secs => sqlc.arg(secs)::float8);

-- name: GetMonitorSeries :many
SELECT
    to_timestamp(
        floor(extract(epoch FROM checked_at) / sqlc.arg(bucket_secs)::float8) * sqlc.arg(bucket_secs)::float8
    ) AS bucket,
    COUNT(*) AS checks,
    COUNT(*) FILTER (WHERE success) AS passed,
    AVG(response_time_ms)::float8 AS avg_ms,
    PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY response_time_ms)::float8 AS p95_ms
FROM check_results
WHERE monitor_id = sqlc.arg(monitor_id)
  AND checked_at >= now() - make_interval(secs => sqlc.arg(secs)::float8)
GROUP BY 1
ORDER BY 1;

-- -- name: GetMonitorUptimeTimeline :many
-- WITH monitor AS (
--     SELECT m.interval_seconds
--     FROM monitors AS m
--     WHERE m.id = $1
-- ),
-- timeline AS (
--     SELECT
--         slots.interval_start,
--         cr.id IS NOT NULL AS has_data,
--         cr.success
--     FROM monitor AS m
--     CROSS JOIN LATERAL generate_series(
--         now() - make_interval(secs => $2),
--         now(),
--         make_interval(secs => m.interval_seconds)
--     ) AS slots(interval_start)
--     LEFT JOIN LATERAL (
--         SELECT
--             cr.id,
--             cr.success
--         FROM check_results AS cr
--         WHERE cr.monitor_id = $1
--           AND cr.checked_at >= slots.interval_start
--           AND cr.checked_at < slots.interval_start
--               + make_interval(secs => m.interval_seconds)
--         ORDER BY cr.checked_at DESC
--         LIMIT 1
--     ) AS cr ON TRUE
-- )
-- SELECT
--     interval_start,
--     CASE
--         WHEN NOT has_data THEN 'no_data'
--         WHEN success THEN 'up'
--         ELSE 'down'
--     END AS status
-- FROM timeline
-- ORDER BY interval_start;

-- name: GetMonitorUptimeTimeline :many
WITH config AS (
    SELECT
        sqlc.arg(window_seconds)::double precision AS window_secs,
        now() - make_interval(secs => sqlc.arg(window_seconds)::double precision) AS range_start,
        CASE
            WHEN sqlc.arg(window_seconds)::double precision <= 3600 THEN 60
            WHEN sqlc.arg(window_seconds)::double precision <= 21600 THEN 120
            WHEN sqlc.arg(window_seconds)::double precision <= 86400 THEN 144
            WHEN sqlc.arg(window_seconds)::double precision <= 604800 THEN 168
            ELSE 180
        END AS desired_bucket_count
),
config_with_interval AS (
    SELECT
        range_start,
        LEAST(
            desired_bucket_count,
            GREATEST(1, FLOOR(window_secs / 30)::integer)
        ) AS bucket_count,
        window_secs / LEAST(
            desired_bucket_count,
            GREATEST(1, FLOOR(window_secs / 30)::integer)
        ) AS bucket_interval_seconds
    FROM config
),
buckets AS (
    SELECT
        c.bucket_interval_seconds,
        (
            c.range_start
            + make_interval(secs => c.bucket_interval_seconds * s.n)
        )::timestamptz AS interval_start,
        (
            c.range_start
            + make_interval(secs => c.bucket_interval_seconds * (s.n + 1))
        )::timestamptz AS interval_end
    FROM config_with_interval AS c
    CROSS JOIN LATERAL generate_series(
        0,
        c.bucket_count - 1
    ) AS s(n)
),
timeline AS (
    SELECT
        b.interval_start,
        b.bucket_interval_seconds,
        COUNT(cr.id) AS total_checks,
        COUNT(cr.id) FILTER (
            WHERE cr.success
        ) AS successful_checks,
        COUNT(cr.id) FILTER (
            WHERE NOT cr.success
        ) AS failed_checks
    FROM buckets AS b
    LEFT JOIN check_results AS cr
        ON cr.monitor_id = $1
        AND cr.checked_at >= b.interval_start
        AND cr.checked_at < b.interval_end
    GROUP BY b.interval_start, b.bucket_interval_seconds
)
SELECT
    interval_start::timestamptz AS interval_start,
    bucket_interval_seconds,
    CASE
        WHEN total_checks = 0 THEN 'no_data'
        WHEN failed_checks = 0 THEN 'up'
        WHEN successful_checks = 0 THEN 'down'
        ELSE 'degraded'
    END AS status
FROM timeline
ORDER BY interval_start;