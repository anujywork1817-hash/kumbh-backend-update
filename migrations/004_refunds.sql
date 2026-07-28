-- ============================================================
-- Refunds for cancelled online-paid bookings
-- Run: psql -U postgres -d kumbh_capsule -f 004_refunds.sql
-- ============================================================

-- ─── Booking cancellation metadata ───────────────────────────────────────────
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS cancelled_at        TIMESTAMPTZ;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS cancellation_reason TEXT;

-- ─── Payments: track how much of a payment has been given back ───────────────
ALTER TABLE payments ADD COLUMN IF NOT EXISTS refunded_amount NUMERIC(10, 2) NOT NULL DEFAULT 0;

-- Widen the payment status enum so a part-refunded payment is representable.
ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_status_check;
ALTER TABLE payments ADD CONSTRAINT payments_status_check
    CHECK (status IN ('pending', 'success', 'failed', 'refunded', 'partially_refunded'));

-- ─── Refunds ─────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS refunds (
    id                       UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    booking_id               UUID NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    payment_id               UUID REFERENCES payments(id) ON DELETE SET NULL,
    user_id                  UUID NOT NULL REFERENCES users(id),

    razorpay_payment_id      VARCHAR(100) NOT NULL,       -- payment being reversed
    razorpay_refund_id       VARCHAR(100) UNIQUE,         -- rfnd_xxx, NULL until gateway accepts

    amount                   NUMERIC(10, 2) NOT NULL,     -- what the guest gets back
    original_amount          NUMERIC(10, 2) NOT NULL,     -- what the guest had paid
    cancellation_fee         NUMERIC(10, 2) NOT NULL DEFAULT 0,
    refund_percent           NUMERIC(5, 2)  NOT NULL DEFAULT 100,
    currency                 VARCHAR(10)    NOT NULL DEFAULT 'INR',

    status                   VARCHAR(20) NOT NULL DEFAULT 'pending'
                                 CHECK (status IN ('pending', 'processed', 'failed')),
    speed                    VARCHAR(20) NOT NULL DEFAULT 'normal',

    policy_label             TEXT,        -- e.g. "Free cancellation - full refund"
    reason                   TEXT,        -- guest supplied cancellation reason
    failure_reason           TEXT,        -- gateway error, if any

    expected_days_min        INT NOT NULL DEFAULT 3,
    expected_days_max        INT NOT NULL DEFAULT 4,
    expected_completion_date DATE,

    processed_at             TIMESTAMPTZ,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_refunds_booking ON refunds(booking_id);
CREATE INDEX IF NOT EXISTS idx_refunds_user    ON refunds(user_id);
CREATE INDEX IF NOT EXISTS idx_refunds_status  ON refunds(status);

-- A booking can only ever have one live refund. A failed one may be retried,
-- which is why failed rows are excluded from the constraint.
CREATE UNIQUE INDEX IF NOT EXISTS uq_refunds_active_booking
    ON refunds(booking_id) WHERE status <> 'failed';
