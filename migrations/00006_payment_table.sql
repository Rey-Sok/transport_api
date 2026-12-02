-- +goose Up
ALTER TABLE payment RENAME TO payments;

ALTER TABLE payments
    DROP CONSTRAINT fk_payment_booking,
    DROP CONSTRAINT fk_payment_method;
ALTER TABLE invoice DROP CONSTRAINT fk_invoice_payment;

ALTER TABLE payments
    ALTER COLUMN payment_id TYPE BIGINT,
    ALTER COLUMN booking_id TYPE BIGINT,
    ALTER COLUMN payment_method_id TYPE BIGINT,
    ALTER COLUMN amount TYPE NUMERIC(12,2),
    ALTER COLUMN currency TYPE VARCHAR(3) USING currency::VARCHAR,
    ALTER COLUMN refund_amount TYPE NUMERIC(12,2);
ALTER TABLE invoice ALTER COLUMN payment_id TYPE BIGINT;

UPDATE payments SET payment_status = UPPER(payment_status);
ALTER TABLE payments ALTER COLUMN payment_status SET DEFAULT 'PENDING';

UPDATE payments
SET transaction_ref = 'legacy-payment-' || payment_id::TEXT || '-' || gen_random_uuid()::TEXT
WHERE transaction_ref IS NULL;

ALTER TABLE payments
    ALTER COLUMN transaction_ref SET NOT NULL,
    ADD COLUMN aba_approval_code VARCHAR(100),
    ADD COLUMN updated_at TIMESTAMPTZ(6) NOT NULL DEFAULT CURRENT_TIMESTAMP;

ALTER TABLE payments
    ADD CONSTRAINT fk_payment_booking FOREIGN KEY (booking_id) REFERENCES booking(booking_id),
    ADD CONSTRAINT fk_payment_method FOREIGN KEY (payment_method_id) REFERENCES payment_method(payment_method_id);
ALTER TABLE invoice
    ADD CONSTRAINT fk_invoice_payment FOREIGN KEY (payment_id) REFERENCES payments(payment_id);

-- +goose Down
ALTER TABLE payments
    DROP CONSTRAINT fk_payment_booking,
    DROP CONSTRAINT fk_payment_method;
ALTER TABLE invoice DROP CONSTRAINT fk_invoice_payment;

ALTER TABLE payments
    ALTER COLUMN transaction_ref DROP NOT NULL,
    DROP COLUMN updated_at,
    DROP COLUMN aba_approval_code;

UPDATE payments SET payment_status = LOWER(payment_status);
ALTER TABLE payments ALTER COLUMN payment_status SET DEFAULT 'pending';

ALTER TABLE payments
    ALTER COLUMN payment_id TYPE INTEGER USING payment_id::INTEGER,
    ALTER COLUMN booking_id TYPE INTEGER USING booking_id::INTEGER,
    ALTER COLUMN payment_method_id TYPE INTEGER USING payment_method_id::INTEGER,
    ALTER COLUMN amount TYPE NUMERIC(10,2),
    ALTER COLUMN currency TYPE CHAR(3) USING currency::CHAR(3),
    ALTER COLUMN refund_amount TYPE NUMERIC(10,2);
ALTER TABLE invoice ALTER COLUMN payment_id TYPE INTEGER;

ALTER TABLE payments RENAME TO payment;

ALTER TABLE payment
    ADD CONSTRAINT fk_payment_booking FOREIGN KEY (booking_id) REFERENCES booking(booking_id),
    ADD CONSTRAINT fk_payment_method FOREIGN KEY (payment_method_id) REFERENCES payment_method(payment_method_id);
ALTER TABLE invoice
    ADD CONSTRAINT fk_invoice_payment FOREIGN KEY (payment_id) REFERENCES payment(payment_id);
