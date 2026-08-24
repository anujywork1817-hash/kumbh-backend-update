-- Multi-room bookings: a guest can now book 1-5 tents of the same type in a
-- single "Rooms & Guests" checkout step. Each physical tent still gets its
-- own booking row (own QR token, own check-in) since check-in scans one
-- capsule at a time — group_id just links the rows created together so
-- payment can charge them as one Razorpay order and confirm them together.
-- NULL group_id (the common case: room_count = 1) behaves exactly as before.
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS group_id UUID NULL;

CREATE INDEX IF NOT EXISTS idx_bookings_group ON bookings(group_id);
