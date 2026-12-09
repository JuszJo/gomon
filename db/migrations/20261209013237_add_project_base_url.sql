-- +goose Up
ALTER TABLE projects
    ADD COLUMN base_url TEXT,
    ADD COLUMN default_headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD CONSTRAINT projects_base_url_check
        CHECK (base_url IS NULL OR base_url ~* '^https?://');

-- +goose Down
ALTER TABLE projects
    DROP CONSTRAINT projects_base_url_check,
    DROP COLUMN default_headers,
    DROP COLUMN base_url;