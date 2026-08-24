-- ============================================================
-- Wishlist — tents a guest saved for later
-- Run: psql -U postgres -d kumbh_capsule -f 007_wishlist.sql
-- ============================================================

CREATE TABLE IF NOT EXISTS wishlists (
    id         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tent_id    UUID NOT NULL REFERENCES tents(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Saving the same tent twice is a no-op, not a second row. The handler's
    -- ON CONFLICT DO NOTHING depends on this constraint existing.
    CONSTRAINT wishlists_user_tent_unique UNIQUE (user_id, tent_id)
);

-- The only read path is "everything this guest saved, newest first".
CREATE INDEX IF NOT EXISTS idx_wishlists_user ON wishlists(user_id, created_at DESC);
