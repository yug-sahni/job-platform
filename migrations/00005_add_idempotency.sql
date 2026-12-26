-- +goose Up
ALTER TABLE jobs
    ADD COLUMN idempotency_key TEXT UNIQUE,
    ADD COLUMN request_hash    TEXT;

-- +goose Down
ALTER TABLE jobs
    DROP COLUMN request_hash,
    DROP COLUMN idempotency_key;