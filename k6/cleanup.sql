-- Deletes every user (and their bookings/payments/refunds) created by a k6
-- load test run. bookings.user_id cascades, but payments.user_id and
-- refunds.user_id do NOT (only their booking_id does), so those must be
-- deleted explicitly before the user row. Safe to re-run.
DELETE FROM payments WHERE user_id IN (SELECT id FROM users WHERE email LIKE 'k6_%@loadtest.local');
DELETE FROM refunds  WHERE user_id IN (SELECT id FROM users WHERE email LIKE 'k6_%@loadtest.local');
DELETE FROM users WHERE email LIKE 'k6_%@loadtest.local';
