DROP TRIGGER IF EXISTS bill_adds_up ON expenses;
DROP TRIGGER IF EXISTS splits_add_up ON expense_splits;
DROP TRIGGER IF EXISTS payers_add_up ON expense_payers;
DROP FUNCTION IF EXISTS check_bill_adds_up();
