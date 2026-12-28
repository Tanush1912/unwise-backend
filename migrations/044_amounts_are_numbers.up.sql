-- "NaN" is a number to Postgres and equal to itself, so a bill of NaN adds up, and no bill of its group can be shown any more.
ALTER TABLE expenses ADD CONSTRAINT expenses_amount_is_number CHECK (total_amount <> 'NaN');
ALTER TABLE expense_payers ADD CONSTRAINT expense_payers_amount_is_number CHECK (amount_paid <> 'NaN');
ALTER TABLE expense_splits ADD CONSTRAINT expense_splits_amount_is_number CHECK (amount <> 'NaN');
