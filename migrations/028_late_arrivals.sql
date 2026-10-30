-- Guests who tell us they are running late (reason, ETA, optional location).
CREATE TABLE IF NOT EXISTS late_arrivals (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id       UUID NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reason           TEXT NOT NULL,
    expected_arrival VARCHAR(60),
    latitude         DOUBLE PRECISION,
    longitude        DOUBLE PRECISION,
    photo_key        TEXT,
    status           VARCHAR(20) NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'acknowledged')),
    acknowledged_by  UUID REFERENCES users(id),
    acknowledged_at  TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_late_arrivals_booking ON late_arrivals(booking_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_late_arrivals_status  ON late_arrivals(status, created_at DESC);