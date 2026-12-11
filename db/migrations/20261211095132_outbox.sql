-- +goose Up
-- (Or place inside your migration file if using golang-migrate / Atlas / SQLx)

CREATE TABLE outbox_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    queue_name TEXT NOT NULL,
    job_name TEXT NOT NULL,
    payload JSONB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT,
    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    locked_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT outbox_jobs_status_check CHECK (status IN ('pending', 'processing', 'completed', 'failed'))
);

-- Speeds up worker polling for ready pending jobs without scanning completed rows
CREATE INDEX idx_outbox_jobs_pending_poll
    ON outbox_jobs (queue_name, available_at, created_at)
    WHERE status = 'pending';

-- +goose Down
DROP INDEX IF EXISTS idx_outbox_jobs_pending_poll;
DROP TABLE IF EXISTS outbox_jobs;