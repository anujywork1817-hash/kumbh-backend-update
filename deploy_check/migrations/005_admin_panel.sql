-- ============================================================
-- Admin panel support: check-in/out tracking, passport review
-- Run: psql -U postgres -d kumbh_capsule -f 005_admin_panel.sql
-- ============================================================

-- ─── Check-in / check-out tracking ───────────────────────────────────────────
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS checked_in_at  TIMESTAMPTZ;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS checked_out_at TIMESTAMPTZ;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS admin_notes    TEXT;

CREATE INDEX IF NOT EXISTS idx_bookings_checked_in ON bookings(checked_in_at);
CREATE INDEX IF NOT EXISTS idx_bookings_created    ON bookings(created_at DESC);

-- ─── Passport verification workflow ──────────────────────────────────────────
-- passport_status flows: none → uploaded → verified | rejected
ALTER TABLE users ADD COLUMN IF NOT EXISTS passport_verified_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS passport_reviewed_by UUID REFERENCES users(id);
ALTER TABLE users ADD COLUMN IF NOT EXISTS passport_reject_note TEXT;

CREATE INDEX IF NOT EXISTS idx_users_passport_status ON users(passport_status);

-- Guard the status values now that admins can set them.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_passport_status_check;
ALTER TABLE users ADD CONSTRAINT users_passport_status_check
    CHECK (passport_status IN ('none', 'uploaded', 'verified', 'rejected'));

-- ─── Free-text search over bookings/guests ───────────────────────────────────
CREATE INDEX IF NOT EXISTS idx_bookings_ref_lower ON bookings(LOWER(booking_ref));
CREATE INDEX IF NOT EXISTS idx_users_name_lower   ON users(LOWER(name));
CREATE INDEX IF NOT EXISTS idx_users_email_lower  ON users(LOWER(email));
