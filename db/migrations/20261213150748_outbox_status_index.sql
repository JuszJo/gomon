-- +goose Up

ALTER TABLE test_outbox_jobs
ADD COLUMN created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

CREATE INDEX idx_test_outbox_jobs_pending
ON test_outbox_jobs (created_at ASC)
WHERE status = 'pending';

CREATE INDEX idx_outbox_jobs_pending
ON outbox_jobs (created_at ASC)
WHERE status = 'pending';


-- +goose Down

DROP INDEX IF EXISTS idx_outbox_jobs_pending;
DROP INDEX IF EXISTS idx_test_outbox_jobs_pending;

ALTER TABLE test_outbox_jobs
DROP COLUMN IF EXISTS updated_at,
DROP COLUMN IF EXISTS created_at;