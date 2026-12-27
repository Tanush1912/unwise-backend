SET lock_timeout = '5s';

CREATE CONSTRAINT TRIGGER payers_add_up AFTER INSERT OR UPDATE OR DELETE ON expense_payers
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_bill_adds_up();

-- A bill has to add up at the end of a request, so a script that uses the REST API needs one request for all of it.
CREATE FUNCTION add_bills(bills JSONB, payers JSONB, splits JSONB) RETURNS VOID LANGUAGE SQL AS $$
    INSERT INTO expenses (id, group_id, paid_by_user_id, total_amount, currency, description, type, category, transaction_timestamp, date_only, time_only, created_at, updated_at, receipt_image_url)
    SELECT id, group_id, paid_by_user_id, total_amount, currency, description, type, category, transaction_timestamp, date_only, time_only, created_at, updated_at, receipt_image_url
    FROM JSONB_POPULATE_RECORDSET(NULL::expenses, bills);
    INSERT INTO expense_payers (id, expense_id, user_id, amount_paid, created_at)
    SELECT id, expense_id, user_id, amount_paid, created_at FROM JSONB_POPULATE_RECORDSET(NULL::expense_payers, payers);
    INSERT INTO expense_splits (id, expense_id, user_id, amount, percentage, created_at, updated_at)
    SELECT id, expense_id, user_id, amount, percentage, created_at, updated_at FROM JSONB_POPULATE_RECORDSET(NULL::expense_splits, splits);
$$;
REVOKE EXECUTE ON FUNCTION add_bills FROM PUBLIC;
DO $$
BEGIN
    -- Supabase lets everyone call a new function.
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN
        REVOKE EXECUTE ON FUNCTION add_bills FROM anon, authenticated;
        GRANT EXECUTE ON FUNCTION add_bills TO service_role;
    END IF;
END $$;
