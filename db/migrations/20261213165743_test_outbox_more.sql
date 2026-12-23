-- +goose Up

ALTER TABLE test_outbox_jobs
ADD COLUMN queue_name TEXT NOT NULL DEFAULT 'default';


-- +goose Down

ALTER TABLE test_outbox_jobs
DROP COLUMN IF EXISTS queue_name;