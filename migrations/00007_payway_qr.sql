-- +goose Up
ALTER TABLE payments
    ADD COLUMN qr_string TEXT,
    ADD COLUMN qr_image TEXT,
    ADD COLUMN qr_deeplink TEXT;

INSERT INTO payment_method (code, name, is_active)
VALUES ('ABA_KHQR', 'ABA KHQR', TRUE)
ON CONFLICT (code) DO NOTHING;

-- +goose Down
ALTER TABLE payments
    DROP COLUMN qr_string,
    DROP COLUMN qr_image,
    DROP COLUMN qr_deeplink;
