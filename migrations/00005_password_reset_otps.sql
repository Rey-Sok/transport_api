-- +goose Up
CREATE TABLE password_reset_otp_requests (
    request_key CHAR(64) PRIMARY KEY,
    last_requested_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE password_reset_otps (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    passenger_id INTEGER REFERENCES passenger(passenger_id) ON DELETE CASCADE,
    staff_id INTEGER REFERENCES staff(staff_id) ON DELETE CASCADE,
    otp_hash CHAR(64) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    verified_at TIMESTAMPTZ,
    invalidated_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT password_reset_otp_owner CHECK ((passenger_id IS NULL) <> (staff_id IS NULL))
);
CREATE INDEX idx_reset_otp_passenger ON password_reset_otps(passenger_id, created_at DESC);
CREATE INDEX idx_reset_otp_staff ON password_reset_otps(staff_id, created_at DESC);

-- Previously issued email-link tokens must not bypass OTP verification.
UPDATE password_reset_token SET used_at = CURRENT_TIMESTAMP WHERE used_at IS NULL;

-- +goose Down
DROP TABLE password_reset_otps;
DROP TABLE password_reset_otp_requests;
