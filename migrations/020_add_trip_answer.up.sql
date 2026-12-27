SET lock_timeout = '5s';

-- Someone's answer to "Is this trip over?". It only counts until the next bill.
ALTER TABLE groups ADD COLUMN trip_over BOOLEAN;
ALTER TABLE groups ADD COLUMN trip_answered_at TIMESTAMPTZ;
