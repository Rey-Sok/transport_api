-- +goose Up
ALTER TABLE staff ADD COLUMN auth_version BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE staff DROP COLUMN auth_version;
