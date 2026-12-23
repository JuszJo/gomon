-- +goose Up

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TABLE monitors (
    id                UUID PRIMARY KEY DEFAULT uuidv7(),
    project_id        UUID NOT NULL REFERENCES projects(id),
    name              TEXT NOT NULL,
    url               TEXT NOT NULL,
    method            TEXT NOT NULL DEFAULT 'GET'
                      CHECK (method IN ('GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE')),
    interval_seconds  INTEGER NOT NULL DEFAULT 300 CHECK (interval_seconds >= 30),
    timeout_ms        INTEGER NOT NULL DEFAULT 10000 CHECK (timeout_ms > 0),
    expected_status   INTEGER NOT NULL DEFAULT 200,
    is_active         BOOLEAN NOT NULL DEFAULT TRUE,
    next_run_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    headers           JSONB NOT NULL DEFAULT '{}'::jsonb,
    query_params      JSONB NOT NULL DEFAULT '{}'::jsonb,
    body              JSONB,
    body_content_type TEXT,

    deleted_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Scheduler: active, non-deleted monitors that are due
CREATE INDEX idx_monitors_due ON monitors (next_run_at)
    WHERE is_active AND deleted_at IS NULL;

-- Dashboard: all monitors in a project
CREATE INDEX idx_monitors_project ON monitors (project_id);

-- updated_at changes only on user-editable columns, not scheduler updates to next_run_at
CREATE TRIGGER trg_monitors_updated_at
BEFORE UPDATE OF name, url, method, interval_seconds, timeout_ms, expected_status,
                 is_active, headers, query_params, body, body_content_type, deleted_at
ON monitors
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at();

CREATE TABLE check_results (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    monitor_id       UUID NOT NULL REFERENCES monitors(id),
    checked_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    status_code      INTEGER,          -- null if no response (timeout, DNS failure)
    response_time_ms INTEGER,
    success          BOOLEAN NOT NULL,
    error_message    TEXT
);

-- Charts and uptime math: results for a monitor, newest first
CREATE INDEX idx_results_monitor_time ON check_results (monitor_id, checked_at DESC);

-- Your existing tables have updated_at but nothing maintains it yet
CREATE TRIGGER trg_users_updated_at
BEFORE UPDATE ON users
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at();

CREATE TRIGGER trg_projects_updated_at
BEFORE UPDATE ON projects
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION set_updated_at();

-- +goose Down
DROP TRIGGER IF EXISTS trg_projects_updated_at ON projects;
DROP TRIGGER IF EXISTS trg_users_updated_at ON users;
DROP TRIGGER IF EXISTS trg_monitors_updated_at ON monitors;

DROP INDEX IF EXISTS idx_results_monitor_time;
DROP TABLE IF EXISTS check_results;

DROP INDEX IF EXISTS idx_monitors_project;
DROP INDEX IF EXISTS idx_monitors_due;
DROP TABLE IF EXISTS monitors;

DROP FUNCTION IF EXISTS set_updated_at();