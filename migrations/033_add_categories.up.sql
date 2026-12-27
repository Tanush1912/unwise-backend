SET lock_timeout = '5s';

-- What a bill was for. Empty until someone looks at the charts. "category" was taken: it tells
-- bills and payments apart.
ALTER TABLE expenses ADD COLUMN spent_on TEXT CHECK (spent_on IN ('food', 'drinks', 'groceries', 'travel', 'stay', 'home', 'fun', 'shopping', 'other'));
-- True when a person chose it. Then nothing else changes it.
ALTER TABLE expenses ADD COLUMN spent_on_chosen BOOLEAN NOT NULL DEFAULT FALSE;
