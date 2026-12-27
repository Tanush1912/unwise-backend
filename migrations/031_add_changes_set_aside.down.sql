DELETE FROM expense_history WHERE action = 'set_aside';
ALTER TABLE expense_history DROP CONSTRAINT expense_history_action_check;
ALTER TABLE expense_history ADD CONSTRAINT expense_history_action_check CHECK (action IN ('added', 'edited', 'deleted', 'restored'));
