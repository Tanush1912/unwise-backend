SET lock_timeout = '5s';

-- Taking something back marks the tap instead of deleting it, with the ID of the request. A
-- request that is repeated on a bad connection then finds that it has been done already.
ALTER TABLE tab_taps ADD COLUMN removed_by VARCHAR(255);
ALTER TABLE tab_taps ADD COLUMN removed_at TIMESTAMPTZ;
