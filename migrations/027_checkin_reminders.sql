-- Tracks which check-in reminders have been sent, so each goes out once.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS checkin_reminder_sent_at TIMESTAMPTZ;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS checkin_late_sent_at      TIMESTAMPTZ;