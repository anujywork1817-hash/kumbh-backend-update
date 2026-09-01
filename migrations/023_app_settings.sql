-- Simple key-value store for admin-editable app settings that don't
-- warrant their own table (support contact info, maintenance mode, etc.).
-- Read publicly (GET /api/v1/settings) so the Flutter app can pick up
-- changes without a release; written only from the admin panel.
CREATE TABLE IF NOT EXISTS app_settings (
    key        VARCHAR(100) PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO app_settings (key, value) VALUES
    ('support_phone', ''),
    ('support_email', ''),
    ('whatsapp_number', ''),
    ('maintenance_mode', 'false'),
    ('maintenance_message', 'We''re making some improvements. Please check back shortly.'),
    ('min_advance_booking_days', '0')
ON CONFLICT (key) DO NOTHING;
