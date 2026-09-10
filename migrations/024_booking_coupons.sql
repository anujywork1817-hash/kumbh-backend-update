-- Lets a booking record which coupon (if any) was applied and how much it
-- discounted, so the receipt/admin view can show real numbers instead of
-- recomputing them later from a coupon that might since have changed.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS coupon_code VARCHAR(30);
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS discount_amount NUMERIC(10, 2) NOT NULL DEFAULT 0;
