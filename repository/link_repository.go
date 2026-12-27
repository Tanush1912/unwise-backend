package repository

import (
	"context"
	"errors"
	"fmt"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

// LinkRepository stores the secret codes behind group links and friend links.
type LinkRepository struct {
	db *database.DB
}

func NewLinkRepository(db *database.DB) *LinkRepository {
	return &LinkRepository{db: db}
}

// GroupCode returns the group's code. The fresh one is used if there is none yet, or on a reset.
func (r *LinkRepository) GroupCode(ctx context.Context, groupID, fresh string, reset bool) (string, error) {
	return r.code(ctx, `UPDATE groups SET link_code = CASE WHEN $3 THEN $2 ELSE COALESCE(link_code, $2) END WHERE id = $1 RETURNING link_code`, groupID, fresh, reset)
}

func (r *LinkRepository) FriendCode(ctx context.Context, userID, fresh string, reset bool) (string, error) {
	return r.code(ctx, `UPDATE users SET friend_code = CASE WHEN $3 THEN $2 ELSE COALESCE(friend_code, $2) END WHERE id = $1 RETURNING friend_code`, userID, fresh, reset)
}

func (r *LinkRepository) code(ctx context.Context, query, id, fresh string, reset bool) (code string, err error) {
	if err := r.db.Pool.QueryRow(ctx, query, id, fresh, reset).Scan(&code); err != nil {
		return "", fmt.Errorf("getting link code: %w", err)
	}
	return code, nil
}

// GroupByCode returns an empty ID when no group has this code.
func (r *LinkRepository) GroupByCode(ctx context.Context, code string) (string, error) {
	return r.find(ctx, `SELECT id FROM groups WHERE link_code = $1`, code)
}

func (r *LinkRepository) UserByCode(ctx context.Context, code string) (string, error) {
	return r.find(ctx, `SELECT id FROM users WHERE friend_code = $1`, code)
}

func (r *LinkRepository) find(ctx context.Context, query, code string) (id string, err error) {
	err = r.db.Pool.QueryRow(ctx, query, code).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("finding link code: %w", err)
	}
	return id, nil
}

func (r *LinkRepository) HasOpenTab(ctx context.Context, groupID string) (hasTab bool, err error) {
	if err := r.db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tabs WHERE group_id = $1 AND closed_at IS NULL)`, groupID).Scan(&hasTab); err != nil {
		return false, fmt.Errorf("checking for an open tab: %w", err)
	}
	return hasTab, nil
}

// Suggestions returns the ones that are still open. Accepting one creates an expense with its ID.
func (r *LinkRepository) Suggestions(ctx context.Context, groupID string) ([]models.Suggestion, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT id, suggested_by, paid_by, description, amount, currency, created_at FROM suggestions s
		WHERE group_id = $1 AND NOT EXISTS (SELECT 1 FROM expenses e WHERE e.id = s.id AND e.group_id = s.group_id)
		ORDER BY created_at`, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting suggestions: %w", err)
	}
	suggestions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[models.Suggestion])
	if err != nil {
		return nil, fmt.Errorf("reading suggestions: %w", err)
	}
	return suggestions, nil
}

// AddSuggestion reports false when the group already has too many open ones.
func (r *LinkRepository) AddSuggestion(ctx context.Context, groupID string, s models.Suggestion, most int) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `
		INSERT INTO suggestions (id, group_id, suggested_by, paid_by, description, amount, currency)
		SELECT $1, $2::varchar, $3, $4, $5, $6, $7
		WHERE (SELECT COUNT(*) FROM suggestions s WHERE group_id = $2::varchar AND NOT EXISTS (SELECT 1 FROM expenses e WHERE e.id = s.id AND e.group_id = s.group_id)) < $8`,
		s.ID, groupID, s.SuggestedBy, s.PaidBy, s.Description, s.Amount, s.Currency, most)
	if err != nil {
		return false, fmt.Errorf("adding suggestion: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *LinkRepository) DeleteSuggestion(ctx context.Context, groupID, id string) error {
	if _, err := r.db.Pool.Exec(ctx, `DELETE FROM suggestions WHERE group_id = $1 AND id = $2`, groupID, id); err != nil {
		return fmt.Errorf("deleting suggestion: %w", err)
	}
	return nil
}
