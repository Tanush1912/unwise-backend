package repository

import (
	"context"
	"fmt"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

type CategoryRepository struct {
	db *database.DB
}

func NewCategoryRepository(db *database.DB) *CategoryRepository {
	return &CategoryRepository{db: db}
}

// Missing returns bills without a category, the newest first, with what the group chose for a bill
// of the same name before.
func (r *CategoryRepository) Missing(ctx context.Context, groupIDs []string, limit int) ([]models.UncategorisedBill, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT e.id, e.description,
		       COALESCE((SELECT string_agg(name, ', ') FROM (SELECT name FROM receipt_items WHERE expense_id = e.id ORDER BY position LIMIT 8) i), ''),
		       COALESCE((SELECT o.spent_on FROM expenses o WHERE o.group_id = e.group_id AND o.spent_on_chosen_at IS NOT NULL AND LOWER(o.description) = LOWER(e.description) ORDER BY o.spent_on_chosen_at DESC LIMIT 1), '')
		FROM expenses e
		WHERE e.group_id = ANY($1) AND e.category = 'EXPENSE' AND e.spent_on IS NULL
		ORDER BY e.date_only DESC LIMIT $2`, groupIDs, limit)
	if err != nil {
		return nil, fmt.Errorf("getting bills without a category: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[models.UncategorisedBill])
}

// Fill saves categories that nobody chose. It never replaces one, because someone can have chosen
// in the meantime.
func (r *CategoryRepository) Fill(ctx context.Context, categories map[string]string) error {
	ids, values := []string{}, []string{}
	for id, category := range categories {
		ids, values = append(ids, id), append(values, category)
	}
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE expenses e SET spent_on = c.category FROM UNNEST($1::text[], $2::text[]) AS c(id, category)
		WHERE e.id = c.id AND e.spent_on IS NULL`, ids, values)
	if err != nil {
		return fmt.Errorf("saving categories: %w", err)
	}
	return nil
}

func (r *CategoryRepository) ByGroup(ctx context.Context, groupID string) (map[string]string, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT id, spent_on FROM expenses WHERE group_id = $1 AND spent_on IS NOT NULL`, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting categories: %w", err)
	}
	categories := map[string]string{}
	var id, category string
	if _, err := pgx.ForEachRow(rows, []any{&id, &category}, func() error {
		categories[id] = category
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading categories: %w", err)
	}
	return categories, nil
}

// Choose leaves updated_at alone, so that it does not get in the way of someone editing the bill.
func (r *CategoryRepository) Choose(ctx context.Context, expenseID, category string) error {
	if _, err := r.db.Pool.Exec(ctx, `UPDATE expenses SET spent_on = $2, spent_on_chosen_at = NOW() WHERE id = $1`, expenseID, category); err != nil {
		return fmt.Errorf("choosing category: %w", err)
	}
	return nil
}

// Spending returns the bills since a date that this person paid for or had a share of, in the
// groups they are in now.
func (r *CategoryRepository) Spending(ctx context.Context, userID, since string) ([]models.SpendingBill, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT e.id, e.group_id, e.description, e.date_only::TEXT, e.currency, COALESCE(e.spent_on, 'other'), e.recurring_id IS NOT NULL,
		       COALESCE((SELECT SUM(amount) FROM expense_splits WHERE expense_id = e.id AND user_id = $1), 0)::FLOAT8 AS share,
		       COALESCE((SELECT SUM(amount_paid) FROM expense_payers WHERE expense_id = e.id AND user_id = $1), 0)::FLOAT8 AS paid,
		       ARRAY(SELECT DISTINCT user_id FROM expense_splits WHERE expense_id = e.id AND amount > 0 AND user_id <> $1)::TEXT[]
		FROM expenses e
		WHERE e.category = 'EXPENSE' AND e.date_only >= $2::DATE
		  AND e.group_id IN (SELECT group_id FROM group_members WHERE user_id = $1)
		  AND (EXISTS (SELECT 1 FROM expense_splits WHERE expense_id = e.id AND user_id = $1 AND amount > 0)
		       OR EXISTS (SELECT 1 FROM expense_payers WHERE expense_id = e.id AND user_id = $1 AND amount_paid > 0))
		ORDER BY e.date_only DESC, e.created_at DESC`, userID, since)
	if err != nil {
		return nil, fmt.Errorf("getting spending: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[models.SpendingBill])
}
