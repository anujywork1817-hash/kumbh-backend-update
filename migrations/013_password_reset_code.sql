-- Password reset switches from an emailed clickable link to an in-app
-- 6-digit code (the app has no web page for a link to land on, so the old
-- flow just showed "site can't be reached" on a phone). The much smaller
-- code space means two different users' codes can legitimately collide, so
-- the old UNIQUE constraint on token has to go — ResetPassword already only
-- ever looks up the most recent unused, unexpired match.
ALTER TABLE password_reset_tokens DROP CONSTRAINT IF EXISTS password_reset_tokens_token_key;
