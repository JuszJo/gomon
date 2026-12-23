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
CREATE INDEX idx_outbox_jobs_pending_poll ON outbox_jobs (queue_name, available_at, created_at) WHERE status = 'pending';


-- +goose StatementBegin
CREATE OR REPLACE FUNCTION notify_outbox_job()
RETURNS TRIGGER AS $$
BEGIN
    PERFORM pg_notify(
        'outbox_jobs',
        NEW.id::TEXT
    );

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER outbox_jobs_notify_trigger
AFTER INSERT ON outbox_jobs
FOR EACH ROW
EXECUTE FUNCTION notify_outbox_job();

-- +goose Down
DROP TRIGGER IF EXISTS outbox_jobs_notify_trigger ON outbox_jobs;
DROP FUNCTION IF EXISTS notify_outbox_job();
DROP INDEX IF EXISTS idx_outbox_jobs_pending_poll;
DROP TABLE IF EXISTS outbox_jobs;