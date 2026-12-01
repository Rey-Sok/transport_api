-- +goose Up
ALTER TABLE location ADD COLUMN address VARCHAR(255);

-- +goose Down
ALTER TABLE location DROP COLUMN address;
