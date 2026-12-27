package repository

import (
	"context"
	"fmt"

	"unwise-backend/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (r *expenseRepository) AddHistory(ctx context.Context, e models.ExpenseEvent) error {
	_, err := r.getQuerier().Exec(ctx, `
		INSERT INTO expense_history (id, expense_id, group_id, user_id, action, before, after) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.NewString(), e.ExpenseID, e.GroupID, e.UserID, e.Action, e.Before, e.After)
	if err != nil {
		return fmt.Errorf("adding history: %w", err)
	}
	return nil
}

// GetHistory returns everything that happened to a bill, the latest first.
func (r *expenseRepository) GetHistory(ctx context.Context, expenseID string) ([]models.ExpenseEvent, error) {
	return r.history(ctx, `WHERE expense_id = $1 ORDER BY created_at DESC`, expenseID)
}

// GetGroupHistory returns the latest changes to the group's bills. New bills are left out.
func (r *expenseRepository) GetGroupHistory(ctx context.Context, groupID string, limit int) ([]models.ExpenseEvent, error) {
	return r.history(ctx, `WHERE group_id = $1 AND action <> 'added' ORDER BY created_at DESC LIMIT $2`, groupID, limit)
}

func (r *expenseRepository) history(ctx context.Context, where string, args ...any) ([]models.ExpenseEvent, error) {
	rows, err := r.getQuerier().Query(ctx, `SELECT id, expense_id, group_id, user_id, action, before, after, created_at FROM expense_history `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("getting history: %w", err)
	}
	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[models.ExpenseEvent])
	if err != nil {
		return nil, fmt.Errorf("reading history: %w", err)
	}
	return events, nil
}

// GetNames skips people it does not find.
func (r *expenseRepository) GetNames(ctx context.Context, userIDs []string) (map[string]string, error) {
	rows, err := r.getQuerier().Query(ctx, `SELECT id, name FROM users WHERE id = ANY($1)`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("getting names: %w", err)
	}
	names := map[string]string{}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		names[id] = name
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading names: %w", err)
	}
	return names, nil
}
