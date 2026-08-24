-- ============================================================
-- Kumbh Mela events — bathing dates (Amrit/Shahi Snan), festival days and
-- other significant dates during the Mela. Distinct from booking dates:
-- this is informational, shown on the app's Kumbh Calendar screen.
-- Run: psql -U postgres -d kumbh_capsule -f 009_kumbh_events.sql
-- ============================================================

CREATE TABLE IF NOT EXISTS kumbh_events (
    id          UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    title       VARCHAR(200) NOT NULL,
    description TEXT,
    event_date  DATE NOT NULL,
    -- snan (bathing date) | festival | general — drives the icon/color the
    -- app uses for the entry, nothing more.
    event_type  VARCHAR(20) NOT NULL DEFAULT 'general',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The app's only read path: chronological order.
CREATE INDEX IF NOT EXISTS idx_kumbh_events_date ON kumbh_events(event_date);
