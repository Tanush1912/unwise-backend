SET lock_timeout = '5s';

ALTER TABLE expense_splits ADD COLUMN shares DECIMAL(8, 2);
ALTER TABLE expenses DROP CONSTRAINT expenses_type_check;
ALTER TABLE expenses ADD CONSTRAINT expenses_type_check CHECK (type IN ('EQUAL', 'PERCENTAGE', 'SHARES', 'ITEMIZED', 'EXACT_AMOUNT'));

-- How new bills in this group are split unless someone changes it.
ALTER TABLE groups ADD COLUMN default_split JSONB;
