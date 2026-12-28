SET lock_timeout = '5s';

-- Pairs of members who settle together, as [["id", "id"]]. Bills and balances do not know about it.
-- It only decides who pays whom.
ALTER TABLE groups ADD COLUMN couples JSONB NOT NULL DEFAULT '[]';
