-- name: GetUserProjectByID :one
SELECT *
FROM projects
WHERE id = $1 AND user_id = $2;

-- name: GetUserProjectsByID :many
SELECT *
FROM projects
WHERE user_id = $1;

-- name: GetUserProjectsBySlug :many
SELECT *
FROM projects
WHERE user_id = $1 AND slug = $2;

-- name: CreateProject :one
INSERT INTO projects (user_id, name, slug)
VALUES ($1, $2, $3)
RETURNING *;