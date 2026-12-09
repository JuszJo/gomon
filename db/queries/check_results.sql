-- name: InsertCheckResult :exec
INSERT INTO check_results (
    monitor_id, checked_at, status_code, response_time_ms, success, error_message
) VALUES (
    $1, $2, $3, $4, $5, $6
);

-- name: ListRecentResults :many
SELECT * FROM check_results
WHERE monitor_id = $1
ORDER BY checked_at DESC
LIMIT $2;

-- name: ListLatestResultsByProject :many
SELECT DISTINCT ON (r.monitor_id) r.*
FROM check_results r
JOIN monitors m ON m.id = r.monitor_id
WHERE m.project_id = $1 AND m.deleted_at IS NULL
ORDER BY r.monitor_id, r.checked_at DESC;