-- Migration: Add QR code support for check-in
-- Run this in psql or via docker exec

-- Add qr_token column to bookings (unique token used in QR code)
ALTER TABLE bookings ADD COLUMN IF NOT EXISTS qr_token VARCHAR(64) UNIQUE;

-- Generate qr_token for all existing bookings
UPDATE bookings SET qr_token = encode(sha256(id::text::bytea), 'hex') WHERE qr_token IS NULL;

-- Make it not null going forward (handled in app)
-- Index for fast QR lookup
CREATE INDEX IF NOT EXISTS idx_bookings_qr_token ON bookings(qr_token);
