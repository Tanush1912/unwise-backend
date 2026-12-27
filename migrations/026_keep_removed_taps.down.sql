DELETE FROM tab_taps WHERE removed_by IS NOT NULL;
ALTER TABLE tab_taps DROP COLUMN IF EXISTS removed_by;
ALTER TABLE tab_taps DROP COLUMN IF EXISTS removed_at;
