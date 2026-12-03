-- name: GetUserByID :one
SELECT id, first_name, last_name, email, password_hash, role, country, created_at, updated_at
FROM users
WHERE id = $1;

-- name: GetUserByEmail :one
SELECT id, first_name, last_name, email, password_hash, role, country, created_at, updated_at
FROM users
WHERE LOWER(email) = LOWER($1);

-- name: ListUsersByCountry :many
SELECT id, first_name, last_name, email, password_hash, role, country, created_at, updated_at
FROM users
WHERE country = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: CreateUser :one
INSERT INTO users (first_name, last_name, email, password_hash, country)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, first_name, last_name, email, password_hash, role, country, created_at, updated_at;