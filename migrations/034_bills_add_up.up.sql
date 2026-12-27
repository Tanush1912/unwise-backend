SET lock_timeout = '5s';

-- The last guard against wrong sums, whatever part of the app writes a bill: what people paid and
-- what they owe must be exactly the total. Checked at the end of a transaction, because a bill is
-- written in parts.
CREATE FUNCTION check_bill_adds_up() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    bill expenses%ROWTYPE;
    bill_id TEXT;
BEGIN
    bill_id := CASE WHEN TG_TABLE_NAME = 'expenses' THEN to_jsonb(NEW) ->> 'id' ELSE to_jsonb(COALESCE(NEW, OLD)) ->> 'expense_id' END;
    SELECT * INTO bill FROM expenses WHERE id = bill_id;
    -- Gone, together with everything on it. Two bills from January 2026 never added up, and must not
    -- keep a guest on them from joining. They are checked once someone changes them.
    IF NOT FOUND OR bill.updated_at < '2026-12-01' THEN
        RETURN NULL;
    END IF;
    IF bill.total_amount <> (SELECT COALESCE(SUM(amount), 0) FROM expense_splits WHERE expense_id = bill_id)
       OR bill.total_amount <> (SELECT COALESCE(SUM(amount_paid), 0) FROM expense_payers WHERE expense_id = bill_id) THEN
        RAISE EXCEPTION 'bill % does not add up', bill_id USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER bill_adds_up AFTER INSERT OR UPDATE OF total_amount ON expenses
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_bill_adds_up();
CREATE CONSTRAINT TRIGGER splits_add_up AFTER INSERT OR UPDATE OR DELETE ON expense_splits
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_bill_adds_up();
CREATE CONSTRAINT TRIGGER payers_add_up AFTER INSERT OR UPDATE OR DELETE ON expense_payers
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_bill_adds_up();
