-- No-show handling: remember who was warned, and let staff put a booking on hold.
ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS noshow_notice_sent_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS noshow_hold BOOLEAN NOT NULL DEFAULT false;