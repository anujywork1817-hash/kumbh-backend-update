-- Multi-currency (Phase 3): foreign guests see the tent price converted to
-- their currency for reference, but the actual Razorpay charge always stays
-- in INR (most Indian merchant accounts, including this one, aren't set up
-- for international settlement). This still lets the system track what a
-- guest was quoted vs. what the rate becomes by the time they pay.
--
-- exchange_rates is append-only (a new row per update, never an overwrite)
-- so "the rate on 12 Aug" stays answerable after "the rate today" changes —
-- this is what makes the FX Gain/Loss report possible and is why a
-- booking's own snapshotted rate is never recalculated retroactively.
CREATE TABLE IF NOT EXISTS exchange_rates (
    id          UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    currency    VARCHAR(3) NOT NULL CHECK (currency IN ('USD', 'EUR', 'GBP', 'AED')),
    rate_to_inr NUMERIC(10, 4) NOT NULL CHECK (rate_to_inr > 0),
    updated_by  UUID REFERENCES users(id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_exchange_rates_currency_date
    ON exchange_rates(currency, created_at DESC);

-- Seed starting rates so the feature works immediately; an admin corrects
-- these from the admin panel as real rates move.
INSERT INTO exchange_rates (currency, rate_to_inr)
SELECT * FROM (VALUES ('USD', 83.0), ('EUR', 90.0), ('GBP', 105.0), ('AED', 22.6)) AS seed(currency, rate)
WHERE NOT EXISTS (SELECT 1 FROM exchange_rates);

-- Booking-time snapshot: display_currency/exchange_rate/foreign_amount are
-- frozen the moment the booking is created and never touched again.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS display_currency VARCHAR(3) NOT NULL DEFAULT 'INR';
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS exchange_rate    NUMERIC(10, 4) NOT NULL DEFAULT 1;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS foreign_amount   NUMERIC(10, 2);

-- Settlement-time snapshot: the rate looked up again when payment actually
-- clears, so a Foreign Exchange Gain/Loss report can compare "what the
-- guest was quoted" against "what the rate had become by settlement" —
-- informational only, since the guest is always actually charged INR.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS settlement_exchange_rate  NUMERIC(10, 4);
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS settlement_foreign_amount NUMERIC(10, 2);
