-- +goose Up
ALTER TABLE jobs ADD COLUMN attempts INT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE jobs DROP COLUMN attempts;