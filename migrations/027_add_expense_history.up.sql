SET lock_timeout = '5s';

-- Who added, changed or deleted a bill, with the whole bill before and after. It has no link to
-- expenses, because it has to outlive them.
CREATE TABLE expense_history (
    id VARCHAR(255) PRIMARY KEY,
    expense_id VARCHAR(255) NOT NULL,
    group_id VARCHAR(255) NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    user_id VARCHAR(255) NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('added', 'edited', 'deleted', 'restored')),
    before JSONB,
    after JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX idx_expense_history_expense ON expense_history(expense_id, created_at);
CREATE INDEX idx_expense_history_group ON expense_history(group_id, created_at) WHERE action <> 'added';

-- Messages come back together with their bill.
ALTER TABLE comments DROP CONSTRAINT comments_expense_id_fkey;

ALTER TABLE expense_history ENABLE ROW LEVEL SECURITY;
