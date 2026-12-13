-- +goose Up
ALTER TABLE test_outbox_jobs
ADD COLUMN status TEXT NOT NULL DEFAULT 'pending'
CHECK (status IN ('pending', 'processing', 'completed', 'failed'));

-- +goose Down
ALTER TABLE test_outbox_jobs
DROP COLUMN status;