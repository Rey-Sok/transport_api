-- +goose Up
ALTER TABLE booking_seat ADD COLUMN checked_in_at TIMESTAMPTZ(6);

-- +goose Down
ALTER TABLE booking_seat DROP COLUMN checked_in_at;
