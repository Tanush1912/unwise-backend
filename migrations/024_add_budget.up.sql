SET lock_timeout = '5s';

-- What a group plans to spend between two dates. It is only compared with the bills.
ALTER TABLE groups ADD COLUMN budget JSONB;
