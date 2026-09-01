-- Push notifications, part 2: real delivery (part 1 — device_tokens,
-- notifications — already existed from the original scaffold but only
-- wrote in-app rows; internal/notify now actually calls FCM).
--
-- Snan/event reminders: a guest picks a Kumbh Calendar date and how long
-- before it to be reminded; a sweeper (events.StartReminderSweeper) fires
-- the push once and marks it sent.
CREATE TABLE IF NOT EXISTS event_reminders (
    id         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    event_id   UUID NOT NULL REFERENCES kumbh_events(id) ON DELETE CASCADE,
    lead_hours INT NOT NULL DEFAULT 24 CHECK (lead_hours > 0),
    sent       BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, event_id)
);

CREATE INDEX IF NOT EXISTS idx_event_reminders_pending
    ON event_reminders(sent) WHERE sent = false;

-- Payment-pending nudge: one reminder push partway through the 15-minute
-- hold window (see booking.pendingHoldMinutes), before the booking expires
-- and its dates are released. This flag stops it firing more than once.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS payment_reminder_sent BOOLEAN NOT NULL DEFAULT false;
