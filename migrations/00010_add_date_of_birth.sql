-- +goose Up
ALTER TABLE passenger
ADD COLUMN date_of_birth DATE;

-- +goose Down
ALTER TABLE passenger
DROP COLUMN date_of_birth;
