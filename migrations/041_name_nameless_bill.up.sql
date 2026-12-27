SET lock_timeout = '5s';

-- A bill from before IDs were checked was saved with an empty one: it counted, but nobody could open, correct or
-- delete it. Its parts only follow a bill that exists, so a copy comes first.
DO $$
DECLARE
    new_id TEXT := gen_random_uuid()::text;
BEGIN
    PERFORM 1 FROM expenses WHERE id = '' FOR UPDATE;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    INSERT INTO expenses SELECT (jsonb_populate_record(e, jsonb_build_object('id', new_id))).* FROM expenses e WHERE id = '';
    UPDATE expense_splits SET expense_id = new_id WHERE expense_id = '';
    UPDATE expense_payers SET expense_id = new_id WHERE expense_id = '';
    UPDATE receipt_items SET expense_id = new_id WHERE expense_id = '';
    UPDATE comments SET expense_id = new_id WHERE expense_id = '';
    UPDATE expense_history SET expense_id = new_id WHERE expense_id = '';
    UPDATE memories SET expense_id = new_id WHERE expense_id = '';
    UPDATE memory_photos SET expense_id = new_id WHERE expense_id = '';
    DELETE FROM expenses WHERE id = '';
END $$;

-- The checks of a bill's sum wait until the end, and a table with waiting checks cannot be changed.
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE expenses ADD CONSTRAINT expenses_id_not_empty CHECK (id <> '');
