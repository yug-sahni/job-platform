-- +goose Up
ALTER TABLE jobs ADD COLUMN lease_until TIMESTAMPTZ;

UPDATE jobs SET lease_until = now() WHERE status = 'running';

CREATE INDEX jobs_running_idx ON jobs (lease_until) WHERE status = 'running';

-- +goose Down
DROP INDEX jobs_running_idx;
ALTER TABLE jobs DROP COLUMN lease_until;