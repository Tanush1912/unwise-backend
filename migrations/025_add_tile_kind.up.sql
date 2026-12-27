SET lock_timeout = '5s';

ALTER TABLE tab_tiles ADD COLUMN kind TEXT NOT NULL DEFAULT 'food' CHECK (kind IN ('food', 'drink'));
UPDATE tab_tiles SET kind = 'drink' WHERE emoji IN ('🍺', '🍹', '🥤', '💧', '🍷', '🥃', '☕', '🍵', '🥥');
