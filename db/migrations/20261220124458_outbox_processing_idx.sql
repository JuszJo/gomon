-- +goose Up
CREATE INDEX idx_outbox_jobs_processing_locked
ON outbox_jobs (locked_at)
WHERE status = 'processing';

-- +goose Down
DROP INDEX idx_outbox_jobs_processing_locked;