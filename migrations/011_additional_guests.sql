-- ============================================================
-- Additional guests — when a booking has more than one guest, the extra
-- guests' name + phone are captured at booking time and shown alongside the
-- booking everywhere the primary guest's details already are: the app,
-- the QR/check-in screen, the confirmation email, WhatsApp, and the admin
-- check-in desk.
-- Run: psql -U postgres -d kumbh_capsule -f 011_additional_guests.sql
-- ============================================================

-- Array of {"name": "...", "phone": "..."} — one entry per guest beyond the
-- primary (booking) guest. Empty array for solo bookings.
ALTER TABLE bookings
  ADD COLUMN IF NOT EXISTS additional_guests JSONB NOT NULL DEFAULT '[]'::jsonb;
