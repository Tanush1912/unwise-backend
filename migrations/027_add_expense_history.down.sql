DELETE FROM comments WHERE NOT EXISTS (SELECT 1 FROM expenses WHERE id = comments.expense_id);
ALTER TABLE comments ADD CONSTRAINT comments_expense_id_fkey FOREIGN KEY (expense_id) REFERENCES expenses(id) ON DELETE CASCADE;
DROP TABLE IF EXISTS expense_history;
