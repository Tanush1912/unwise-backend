SET lock_timeout = '5s';

-- Someone changed a bill without a connection, and then chose what others had made of it.
ALTER TABLE expense_history DROP CONSTRAINT expense_history_action_check;
ALTER TABLE expense_history ADD CONSTRAINT expense_history_action_check CHECK (action IN ('added', 'edited', 'deleted', 'restored', 'set_aside'));
