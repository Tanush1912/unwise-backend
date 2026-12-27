UPDATE expenses SET type = 'EXACT_AMOUNT' WHERE type = 'SHARES';
ALTER TABLE expenses DROP CONSTRAINT expenses_type_check;
ALTER TABLE expenses ADD CONSTRAINT expenses_type_check CHECK (type IN ('EQUAL', 'PERCENTAGE', 'ITEMIZED', 'EXACT_AMOUNT'));
ALTER TABLE expense_splits DROP COLUMN IF EXISTS shares;
ALTER TABLE groups DROP COLUMN IF EXISTS default_split;
