-- Tent categories are being renamed from a room-size naming (single/double/
-- luxury) to a tier naming (regular/premium/deluxe) — bed count (single vs
-- double) is now a choice the guest makes at booking time, independent of
-- which tier the tent itself is. Drop the old CHECK constraint (auto-named
-- by Postgres, so found dynamically rather than hardcoding a guessed name),
-- remap existing rows, then add the constraint back for the new values.
DO $$
DECLARE
    con_name text;
BEGIN
    SELECT conname INTO con_name
    FROM pg_constraint
    WHERE conrelid = 'tents'::regclass
      AND contype = 'c'
      AND pg_get_constraintdef(oid) ILIKE '%type%single%double%luxury%';

    IF con_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE tents DROP CONSTRAINT %I', con_name);
    END IF;
END $$;

UPDATE tents SET type = CASE type
    WHEN 'single' THEN 'regular'
    WHEN 'double' THEN 'premium'
    WHEN 'luxury' THEN 'deluxe'
    ELSE type
END
WHERE type IN ('single', 'double', 'luxury');

ALTER TABLE tents
    ADD CONSTRAINT tents_type_check CHECK (type IN ('regular', 'premium', 'deluxe'));
