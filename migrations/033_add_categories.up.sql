SET lock_timeout = '5s';

-- What a bill was for. Empty until someone looks at the charts. "category" was taken: it tells
-- bills and payments apart.
ALTER TABLE expenses ADD COLUMN spent_on TEXT CHECK (spent_on IN ('food', 'drinks', 'groceries', 'travel', 'stay', 'home', 'fun', 'shopping', 'other'));
-- When a person chose it. Then nothing else changes it, and the next bill of that name follows it.
ALTER TABLE expenses ADD COLUMN spent_on_chosen_at TIMESTAMPTZ;
CREATE INDEX idx_expenses_chosen_category ON expenses(group_id, LOWER(description), spent_on_chosen_at DESC) WHERE spent_on_chosen_at IS NOT NULL;
