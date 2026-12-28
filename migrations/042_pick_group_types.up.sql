SET lock_timeout = '5s';

-- The form used to start on "Home", so that says nothing about whether someone chose it. The others were chosen.
-- A type that nobody picked is worked out from the bills.
ALTER TABLE groups ADD COLUMN is_type_picked BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE groups SET is_type_picked = TRUE WHERE type IN ('TRIP', 'COUPLE');
