-- ============================================================
-- Offers — admin-authored promotions shown in the visitor app
-- Run: psql -U postgres -d kumbh_capsule -f 010_offers.sql
-- ============================================================

CREATE TABLE IF NOT EXISTS offers (
    id            UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    title         VARCHAR(200) NOT NULL,
    description   TEXT NOT NULL,
    -- Short badge text, e.g. "20% OFF" or "Free Breakfast" — the app renders
    -- this as a highlighted chip rather than parsing it out of the description.
    discount_text VARCHAR(50),
    image_url     TEXT,
    -- NULL means no expiry. Past valid_until hides it from the public list
    -- without an admin having to remember to delete/unpublish it.
    valid_until   DATE,
    is_active     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The app's only read path: active, unexpired offers, newest first.
CREATE INDEX IF NOT EXISTS idx_offers_active
    ON offers(is_active, valid_until, created_at DESC);
