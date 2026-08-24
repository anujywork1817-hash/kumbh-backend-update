-- ============================================================
-- Store passport files as host-relative paths
-- Run: psql -U postgres -d kumbh_capsule -f 006_passport_relative_urls.sql
-- ============================================================
--
-- Uploads used to bake an absolute URL into the row, built from APP_URL with a
-- hardcoded "http://localhost:8082" fallback. That port was wrong, and an
-- absolute localhost URL is meaningless to a phone or to the admin console on
-- another host — the stored link pointed at a dead server, so reviewers saw a
-- broken image. Paths are now relative and each client resolves them against
-- whatever API host it is already talking to.

UPDATE users
SET passport_url = '/uploads/' || split_part(passport_url, '/uploads/', 2)
WHERE passport_url IS NOT NULL
  AND passport_url LIKE '%/uploads/%'
  AND passport_url NOT LIKE '/uploads/%';

-- Anything that somehow lost its /uploads/ segment is unusable as a link;
-- clear it so the UI shows "no file on record" rather than a broken image.
UPDATE users
SET passport_url = NULL
WHERE passport_url IS NOT NULL
  AND passport_url NOT LIKE '/uploads/%';
