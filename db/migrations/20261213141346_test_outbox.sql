-- +goose Up

CREATE TABLE test_outbox_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_name TEXT NOT NULL,
    payload JSONB NOT NULL
);

-- +goose StatementBegin

CREATE OR REPLACE FUNCTION notify_test_outbox_job()
RETURNS TRIGGER AS $$
BEGIN
    PERFORM pg_notify(
        'test_outbox_jobs',
        NEW.id::TEXT
    );

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- +goose StatementEnd

CREATE TRIGGER test_outbox_jobs_notify_trigger
AFTER INSERT ON test_outbox_jobs
FOR EACH ROW
EXECUTE FUNCTION notify_test_outbox_job();


-- +goose Down
DROP TRIGGER IF EXISTS test_outbox_jobs_notify_trigger
ON test_outbox_jobs;

DROP FUNCTION IF EXISTS notify_test_outbox_job();

DROP TABLE IF EXISTS test_outbox_jobs;
