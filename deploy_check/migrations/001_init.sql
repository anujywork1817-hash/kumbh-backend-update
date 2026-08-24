-- ============================================================
-- Nashik Kumbh Capsule Tent Booking — Database Migration
-- Run: psql -U postgres -d kumbh_capsule -f 001_init.sql
-- ============================================================

-- Enable UUID extension
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

-- ─── Booking sequence for human-readable ref ─────────────────────────────────
CREATE SEQUENCE IF NOT EXISTS booking_seq START 1;

-- ─── Users ───────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS users (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    name            VARCHAR(100) NOT NULL,
    email           VARCHAR(255) UNIQUE NOT NULL,
    phone           VARCHAR(20) NOT NULL,
    password_hash   TEXT NOT NULL,
    role            VARCHAR(20) NOT NULL DEFAULT 'guest' CHECK (role IN ('guest', 'admin')),
    nationality     VARCHAR(100) NOT NULL,
    passport_no     VARCHAR(50),
    country         VARCHAR(100) NOT NULL,
    is_verified     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_users_email ON users(email);

-- ─── Tents ───────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS tents (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tent_number     VARCHAR(20) UNIQUE NOT NULL,
    type            VARCHAR(20) NOT NULL CHECK (type IN ('single', 'double', 'luxury')),
    capacity        INT NOT NULL DEFAULT 1,
    price_per_day   NUMERIC(10, 2) NOT NULL,
    location        VARCHAR(100) NOT NULL,           -- Zone A / Zone B etc.
    amenities       TEXT[] NOT NULL DEFAULT '{}',
    image_urls      TEXT[] NOT NULL DEFAULT '{}',
    description     TEXT,
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tents_type ON tents(type);
CREATE INDEX IF NOT EXISTS idx_tents_active ON tents(is_active);

-- ─── Bookings ─────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS bookings (
    id              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    booking_ref     VARCHAR(30) UNIQUE NOT NULL,     -- KMB-2025-00001
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tent_id         UUID NOT NULL REFERENCES tents(id),
    check_in_date   DATE NOT NULL,
    check_out_date  DATE NOT NULL,
    nights          INT NOT NULL,
    guests          INT NOT NULL DEFAULT 1,
    total_amount    NUMERIC(10, 2) NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'confirmed', 'cancelled', 'completed')),
    special_request TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_dates CHECK (check_out_date > check_in_date)
);

CREATE INDEX IF NOT EXISTS idx_bookings_user   ON bookings(user_id);
CREATE INDEX IF NOT EXISTS idx_bookings_tent   ON bookings(tent_id);
CREATE INDEX IF NOT EXISTS idx_bookings_status ON bookings(status);
CREATE INDEX IF NOT EXISTS idx_bookings_dates  ON bookings(check_in_date, check_out_date);

-- ─── Payments ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS payments (
    id                      UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    booking_id              UUID NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    user_id                 UUID NOT NULL REFERENCES users(id),
    razorpay_order_id       VARCHAR(100) UNIQUE NOT NULL,
    razorpay_payment_id     VARCHAR(100),
    razorpay_signature      TEXT,
    amount                  NUMERIC(10, 2) NOT NULL,
    currency                VARCHAR(10) NOT NULL DEFAULT 'INR',
    status                  VARCHAR(20) NOT NULL DEFAULT 'pending'
                                CHECK (status IN ('pending', 'success', 'failed', 'refunded')),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_payments_booking ON payments(booking_id);
CREATE INDEX IF NOT EXISTS idx_payments_status  ON payments(status);

-- ─── Seed default admin ───────────────────────────────────────────────────────
-- Password: Admin@123  (bcrypt, cost 10 — CHANGE THIS IN PRODUCTION!)
-- Regenerate with: bcrypt.GenerateFromPassword([]byte("<new password>"), 10)
INSERT INTO users (id, name, email, phone, password_hash, role, nationality, country, is_verified)
VALUES (
    uuid_generate_v4(),
    'Admin',
    'admin@kumbhcapsule.com',
    '+911234567890',
    '$2a$10$DuPdRGVUoywmFP2.xjkqNO/E.RkzKXO7xU4GQSmHiKv98p7B/WZjO',
    'admin',
    'Indian',
    'India',
    TRUE
) ON CONFLICT (email) DO NOTHING;

-- ─── Seed sample tents ────────────────────────────────────────────────────────
INSERT INTO tents (tent_number, type, capacity, price_per_day, location, amenities, description) VALUES
('CAP-A01', 'single', 1, 1500.00, 'Zone A - Godavari Riverside',
 ARRAY['AC', 'WiFi', 'Locker', 'Charging Point'], 'Compact single capsule with premium Godavari view'),
('CAP-A02', 'single', 1, 1500.00, 'Zone A - Godavari Riverside',
 ARRAY['AC', 'WiFi', 'Locker', 'Charging Point'], 'Compact single capsule with riverside access'),
('CAP-B01', 'double', 2, 2500.00, 'Zone B - Panchvati',
 ARRAY['AC', 'WiFi', 'Locker', 'Charging Point', 'Breakfast'], 'Double capsule near Panchvati ghats'),
('CAP-B02', 'double', 2, 2500.00, 'Zone B - Panchvati',
 ARRAY['AC', 'WiFi', 'Locker', 'Charging Point', 'Breakfast'], 'Spacious double capsule, Panchvati zone'),
('CAP-L01', 'luxury', 2, 5000.00, 'Zone C - VIP Enclosure',
 ARRAY['AC', 'WiFi', 'Locker', 'Charging Point', 'Breakfast', 'Private Toilet', 'Mini Fridge', 'Daily Housekeeping'],
 'Premium luxury capsule with all modern amenities')
ON CONFLICT (tent_number) DO NOTHING;
