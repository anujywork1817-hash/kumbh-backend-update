-- ============================================================
-- News — admin-authored announcements shown in the visitor app
-- Run: psql -U postgres -d kumbh_capsule -f 008_news.sql
-- ============================================================

CREATE TABLE IF NOT EXISTS news (
    id           UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    title        VARCHAR(200) NOT NULL,
    body         TEXT NOT NULL,
    image_url    TEXT,
    -- Drafts stay out of the app until an admin is ready to publish them.
    is_published BOOLEAN NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The app's only read path: published items, newest first.
CREATE INDEX IF NOT EXISTS idx_news_published
    ON news(is_published, created_at DESC);
