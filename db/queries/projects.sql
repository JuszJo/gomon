-- name: GetUserProjectByID :one
SELECT *
FROM projects
WHERE id = $1 AND user_id = $2;

-- name: GetUserProjectsByID :many
SELECT *
FROM projects
WHERE user_id = $1;

-- name: GetUserProjectBySlug :one
SELECT *
FROM projects
WHERE user_id = $1 AND slug = $2;

-- name: CreateProject :one
INSERT INTO projects (user_id, name, slug)
VALUES ($1, $2, $3)
RETURNING *;

-- name: UpdateProjectBaseConfig :one
UPDATE projects
SET base_url = sqlc.narg('base_url'), default_headers = sqlc.arg('default_headers')
WHERE id = sqlc.arg('id') AND user_id = sqlc.arg('user_id')
RETURNING *;