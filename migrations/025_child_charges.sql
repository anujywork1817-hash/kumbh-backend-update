-- Extra-person child charges: children 5 and under travel free; above 5,
-- a flat fee applies once per booking (not per night, not split per room).
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS children_under5 INT NOT NULL DEFAULT 0;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS children_above5 INT NOT NULL DEFAULT 0;
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS child_fee NUMERIC(10,2) NOT NULL DEFAULT 0;
