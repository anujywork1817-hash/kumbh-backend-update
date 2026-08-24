-- Run this once against your PostgreSQL database
-- Adds profile_image_url column to users table

ALTER TABLE users
  ADD COLUMN IF NOT EXISTS profile_image_url TEXT DEFAULT NULL;