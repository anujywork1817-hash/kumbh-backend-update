-- In-app tent reviews. Previously "Rate & Review" just opened the guest's
-- email app with a mailto: link — nothing was ever stored, so no one could
-- see past reviews. This makes review submission an actual API call, tied
-- to a specific completed booking (you can't review a stay you didn't have),
-- and other guests see it while browsing/booking that same tent.
CREATE TABLE IF NOT EXISTS tent_reviews (
    id         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    booking_id UUID NOT NULL UNIQUE REFERENCES bookings(id) ON DELETE CASCADE,
    tent_id    UUID NOT NULL REFERENCES tents(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    rating     INT NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment    TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tent_reviews_tent ON tent_reviews(tent_id, created_at DESC);
