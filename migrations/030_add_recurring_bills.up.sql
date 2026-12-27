SET lock_timeout = '5s';

CREATE TABLE recurring_bills (
    id VARCHAR(255) PRIMARY KEY,
    group_id VARCHAR(255) NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    -- Who set it up. New bills are added in their name.
    user_id VARCHAR(255) NOT NULL,
    every TEXT NOT NULL CHECK (every IN ('week', 'month', 'year')),
    -- The date of the first bill. The others are counted from it, so that a bill on the 31st goes
    -- back to the 31st after a shorter month.
    start_on DATE NOT NULL,
    next_on DATE NOT NULL,
    time_zone TEXT NOT NULL,
    bill JSONB NOT NULL,
    -- Why no more bills are added until someone looks at it.
    problem TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_recurring_bills_group ON recurring_bills(group_id, next_on);

ALTER TABLE expenses ADD COLUMN recurring_id VARCHAR(255);

ALTER TABLE recurring_bills ENABLE ROW LEVEL SECURITY;
