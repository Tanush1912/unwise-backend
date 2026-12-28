package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

type RecurringRepository struct {
	db *database.DB
}

func NewRecurringRepository(db *database.DB) *RecurringRepository {
	return &RecurringRepository{db: db}
}

const recurringColumns = `id, group_id, user_id, every, start_on, next_on, time_zone, bill, problem`

func (r *RecurringRepository) list(ctx context.Context, where string, args ...any) ([]models.RecurringBill, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT `+recurringColumns+` FROM recurring_bills `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("getting recurring bills: %w", err)
	}
	bills, err := pgx.CollectRows(rows, pgx.RowToStructByPos[models.RecurringBill])
	if err != nil {
		return nil, fmt.Errorf("reading recurring bills: %w", err)
	}
	return bills, nil
}

func (r *RecurringRepository) ByGroup(ctx context.Context, groupID string) ([]models.RecurringBill, error) {
	return r.list(ctx, `WHERE group_id = $1 ORDER BY next_on, id`, groupID)
}

func (r *RecurringRepository) ByID(ctx context.Context, id string) (*models.RecurringBill, error) {
	bills, err := r.list(ctx, `WHERE id = $1`, id)
	if err != nil || len(bills) == 0 {
		return nil, err
	}
	return &bills[0], nil
}

// Due returns what could be due by the given date in one group, or in all groups of a user.
func (r *RecurringRepository) Due(ctx context.Context, groupID, userID string, by time.Time) ([]models.RecurringBill, error) {
	return r.list(ctx, `
		WHERE next_on <= $1 AND problem = '' AND (group_id = $2 OR group_id IN (SELECT group_id FROM group_members WHERE user_id = $3))
		ORDER BY id`, by, groupID, userID)
}

// Lock returns the bill as it is now, and makes others wait. It returns nil when it was stopped.
func (r *RecurringRepository) Lock(ctx context.Context, q database.Querier, id string) (*models.RecurringBill, error) {
	rows, err := q.Query(ctx, `SELECT `+recurringColumns+` FROM recurring_bills WHERE id = $1 FOR UPDATE`, id)
	if err != nil {
		return nil, fmt.Errorf("locking recurring bill: %w", err)
	}
	bill, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[models.RecurringBill])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading recurring bill: %w", err)
	}
	return &bill, nil
}

func (r *RecurringRepository) SetNext(ctx context.Context, q database.Querier, id string, next time.Time) error {
	if _, err := q.Exec(ctx, `UPDATE recurring_bills SET next_on = $2 WHERE id = $1`, id, next); err != nil {
		return fmt.Errorf("moving recurring bill on: %w", err)
	}
	return nil
}

func (r *RecurringRepository) SetProblem(ctx context.Context, id, problem string) error {
	if _, err := r.db.Pool.Exec(ctx, `UPDATE recurring_bills SET problem = $2 WHERE id = $1`, id, problem); err != nil {
		return fmt.Errorf("pausing recurring bill: %w", err)
	}
	return nil
}

// Add reports false when the bill repeats already.
func (r *RecurringRepository) Add(ctx context.Context, b models.RecurringBill, expenseID string) (isAdded bool, err error) {
	err = r.db.WithTx(ctx, func(q database.Querier) error {
		// The group first, like everything else that changes a bill. It also makes two people who
		// repeat the same bill go one after the other.
		if _, err := q.Exec(ctx, `SELECT 1 FROM groups WHERE id = $1 FOR UPDATE`, b.GroupID); err != nil {
			return fmt.Errorf("locking group: %w", err)
		}
		tag, err := q.Exec(ctx, `
			UPDATE expenses SET recurring_id = $1 WHERE id = $2
			AND NOT EXISTS (SELECT 1 FROM recurring_bills WHERE id = expenses.recurring_id)`, b.ID, expenseID)
		if err != nil {
			return fmt.Errorf("marking recurring bill: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		isAdded = true
		if _, err := q.Exec(ctx, `
			INSERT INTO recurring_bills (`+recurringColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '')`,
			b.ID, b.GroupID, b.UserID, b.Every, b.StartOn, b.NextOn, b.TimeZone, b.Bill); err != nil {
			return fmt.Errorf("adding recurring bill: %w", err)
		}
		return nil
	})
	return isAdded, err
}

// SetBill changes what the next bills look like. When there was a problem, it starts again from
// the given date. Otherwise the date is left alone, because a bill can be added at this moment.
func (r *RecurringRepository) SetBill(ctx context.Context, id string, bill *models.ExpenseVersion, next time.Time) error {
	if _, err := r.db.Pool.Exec(ctx, `UPDATE recurring_bills SET bill = $2, next_on = CASE WHEN problem = '' THEN next_on ELSE $3 END, problem = '' WHERE id = $1`, id, bill, next); err != nil {
		return fmt.Errorf("changing recurring bill: %w", err)
	}
	return nil
}

// IsLatest reports whether no later bill was added by the same repeating one.
func (r *RecurringRepository) IsLatest(ctx context.Context, id, expenseID string) (isLatest bool, err error) {
	err = r.db.Pool.QueryRow(ctx, `
		SELECT NOT EXISTS (SELECT 1 FROM expenses l JOIN expenses e ON e.id = $2 WHERE l.recurring_id = $1 AND l.id <> e.id AND l.transaction_timestamp > e.transaction_timestamp)`, id, expenseID).Scan(&isLatest)
	if err != nil {
		return false, fmt.Errorf("finding later bills: %w", err)
	}
	return isLatest, nil
}

func (r *RecurringRepository) Delete(ctx context.Context, id string) error {
	if _, err := r.db.Pool.Exec(ctx, `DELETE FROM recurring_bills WHERE id = $1`, id); err != nil {
		return fmt.Errorf("stopping recurring bill: %w", err)
	}
	return nil
}
