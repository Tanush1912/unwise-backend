SET lock_timeout = '5s';

-- One plate for several people: everyone who taps it shares it, instead of ordering their own.
ALTER TABLE tab_tiles ADD COLUMN is_shared BOOLEAN NOT NULL DEFAULT FALSE;

-- The link still lets people join, but shows no bills or balances before that.
ALTER TABLE groups ADD COLUMN link_hides_bills BOOLEAN NOT NULL DEFAULT FALSE;
