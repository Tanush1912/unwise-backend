SET lock_timeout = '5s';

-- What someone without an account says they had, by position on the receipt. It moves no money: a
-- member looks at it and saves the bill. It only counts for the version of the bill that they saw.
CREATE TABLE item_claims (
    expense_id VARCHAR(255) NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    user_id VARCHAR(255) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    items INTEGER[] NOT NULL,
    version TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (expense_id, user_id)
);
ALTER TABLE item_claims ENABLE ROW LEVEL SECURITY;
