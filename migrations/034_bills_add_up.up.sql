SET lock_timeout = '5s';

-- The last guard against wrong sums, whatever part of the app writes a bill: what people paid and
-- what they owe must be exactly the total. Checked at the end of a transaction, because a bill is
-- written in parts. The other two tables have a migration each: one transaction that waits for
-- several of these tables can end in a deadlock with someone who is just joining a group.
CREATE FUNCTION check_bill_adds_up() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    bill expenses%ROWTYPE;
    key TEXT := CASE WHEN TG_TABLE_NAME = 'expenses' THEN 'id' ELSE 'expense_id' END;
BEGIN
    -- Both bills, when something moves from one to the other. Bills that are gone, together with
    -- everything on them, are not found. Two from January 2026 never added up, and must not keep a
    -- guest on them from joining. They are checked once someone changes them.
    FOR bill IN
        SELECT * FROM expenses WHERE id IN (to_jsonb(OLD) ->> key, to_jsonb(NEW) ->> key) AND updated_at >= '2026-12-01 00:00+00'
    LOOP
        IF bill.total_amount <> (SELECT COALESCE(SUM(amount), 0) FROM expense_splits WHERE expense_id = bill.id)
           OR bill.total_amount <> (SELECT COALESCE(SUM(amount_paid), 0) FROM expense_payers WHERE expense_id = bill.id) THEN
            RAISE EXCEPTION 'bill % does not add up', bill.id USING ERRCODE = 'check_violation';
        END IF;
    END LOOP;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER bill_adds_up AFTER INSERT OR UPDATE OF total_amount ON expenses
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_bill_adds_up();
