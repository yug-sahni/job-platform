-- +goose Up
ALTER TABLE jobs
    ADD COLUMN max_attempts INT         NOT NULL DEFAULT 5,
    ADD COLUMN run_at       TIMESTAMPTZ NOT NULL DEFAULT now();

DROP INDEX jobs_queued_idx;
CREATE INDEX jobs_queued_idx ON jobs (run_at, id) WHERE status = 'queued';

-- +goose Down
DROP INDEX jobs_queued_idx;
CREATE INDEX jobs_queued_idx ON jobs (id) WHERE status = 'queued';

ALTER TABLE jobs
    DROP COLUMN run_at,
    DROP COLUMN max_attempts;