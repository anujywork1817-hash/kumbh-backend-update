-- GST on bookings: India's hotel-accommodation slab — a tent priced under
-- ₹7,500/night is taxed at 12% (6% CGST + 6% SGST), ₹7,500/night or above at
-- 18% (9% + 9%). The threshold is checked against the tent's per-night rate,
-- not the total stay cost, matching the real GST rule. GST is added on top
-- of the room charge: total_amount = base_amount + cgst_amount + sgst_amount.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS base_amount NUMERIC(10, 2);
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS cgst_amount NUMERIC(10, 2) NOT NULL DEFAULT 0;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS sgst_amount NUMERIC(10, 2) NOT NULL DEFAULT 0;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS gst_rate    NUMERIC(5, 2)  NOT NULL DEFAULT 0;

-- Backfill: bookings made before GST existed were never taxed — record them
-- as their own base amount with zero tax rather than leaving base_amount
-- NULL, so every row is self-consistent (base + cgst + sgst = total).
UPDATE bookings SET base_amount = total_amount WHERE base_amount IS NULL;

ALTER TABLE bookings ALTER COLUMN base_amount SET NOT NULL;
