package repository

import (
	"context"
	"fmt"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

type TicketRepository struct {
	db *database.DB
}

func NewTicketRepository(db *database.DB) *TicketRepository {
	return &TicketRepository{db: db}
}

// canSee is about ticket t and the user in $2, who has to be in the group too.
const canSee = `(t.user_id = $2 OR t.people IS NULL OR $2 = ANY(t.people))
	AND EXISTS (SELECT 1 FROM group_members m WHERE m.group_id = t.group_id AND m.user_id = $2)`

func (r *TicketRepository) ByGroup(ctx context.Context, groupID, userID string) ([]models.Ticket, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT id, user_id, title, day::TEXT, pages, people, '{}'::TEXT[] FROM tickets t
		WHERE group_id = $1 AND `+canSee+` ORDER BY day NULLS LAST, created_at`, groupID, userID)
	if err != nil {
		return nil, fmt.Errorf("getting tickets: %w", err)
	}
	tickets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[models.Ticket])
	if err != nil {
		return nil, fmt.Errorf("reading tickets: %w", err)
	}
	return tickets, nil
}

// Add reports false when the group has too many.
func (r *TicketRepository) Add(ctx context.Context, groupID string, t models.Ticket, most int) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `
		INSERT INTO tickets (id, group_id, user_id, title, day, pages, people)
		SELECT $1, $2::VARCHAR, $3, $4, $5::DATE, $6, $7::TEXT[] WHERE (SELECT COUNT(*) FROM tickets WHERE group_id = $2::VARCHAR) < $8`,
		t.ID, groupID, t.UserID, t.Title, t.Day, t.Pages, t.People, most)
	if err != nil {
		return false, fmt.Errorf("adding ticket: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// canChange is for the one who added ticket t, or anyone who can see it once they have left.
const canChange = canSee + ` AND (t.user_id = $2 OR NOT EXISTS (SELECT 1 FROM group_members m WHERE m.group_id = t.group_id AND m.user_id = t.user_id))`

// GroupToChange returns "" when there is no such ticket that this user can change.
func (r *TicketRepository) GroupToChange(ctx context.Context, id, userID string) (groupID string, err error) {
	if err = r.db.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(group_id), '') FROM tickets t WHERE id = $1 AND `+canChange, id, userID).Scan(&groupID); err != nil {
		return "", fmt.Errorf("getting ticket: %w", err)
	}
	return groupID, nil
}

func (r *TicketRepository) Change(ctx context.Context, t models.Ticket) error {
	if _, err := r.db.Pool.Exec(ctx, `UPDATE tickets SET title = $2, day = $3::DATE, people = $4::TEXT[] WHERE id = $1`, t.ID, t.Title, t.Day, t.People); err != nil {
		return fmt.Errorf("changing ticket: %w", err)
	}
	return nil
}

// Delete returns how many pages the ticket had.
func (r *TicketRepository) Delete(ctx context.Context, id string) (pages int, err error) {
	if err = r.db.Pool.QueryRow(ctx, `WITH gone AS (DELETE FROM tickets WHERE id = $1 RETURNING pages) SELECT COALESCE(MAX(pages), 0) FROM gone`, id).Scan(&pages); err != nil {
		return 0, fmt.Errorf("deleting ticket: %w", err)
	}
	return pages, nil
}
