package repository

import (
	"context"
	"fmt"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

type MemoryRepository struct {
	db *database.DB
}

func NewMemoryRepository(db *database.DB) *MemoryRepository {
	return &MemoryRepository{db: db}
}

// ByGroup returns the memories of bills that still exist, by the ID of the bill.
func (r *MemoryRepository) ByGroup(ctx context.Context, groupID string) (map[string]*models.Memory, error) {
	memories := map[string]*models.Memory{}
	of := func(expenseID string) *models.Memory {
		if memories[expenseID] == nil {
			memories[expenseID] = &models.Memory{Photos: []models.MemoryPhoto{}}
		}
		return memories[expenseID]
	}
	rows, err := r.db.Pool.Query(ctx, `
		SELECT m.expense_id, m.place, m.note FROM memories m JOIN expenses e ON e.id = m.expense_id
		WHERE m.group_id = $1 AND (m.place <> '' OR m.note <> '')`, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting memories: %w", err)
	}
	var expenseID, a, b string
	if _, err := pgx.ForEachRow(rows, []any{&expenseID, &a, &b}, func() error {
		of(expenseID).Place, of(expenseID).Note = a, b
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading memories: %w", err)
	}
	rows, err = r.db.Pool.Query(ctx, `
		SELECT p.expense_id, p.id, p.user_id FROM memory_photos p JOIN expenses e ON e.id = p.expense_id
		WHERE p.group_id = $1 ORDER BY p.created_at`, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting photos: %w", err)
	}
	if _, err := pgx.ForEachRow(rows, []any{&expenseID, &a, &b}, func() error {
		of(expenseID).Photos = append(of(expenseID).Photos, models.MemoryPhoto{ID: a, UserID: b})
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading photos: %w", err)
	}
	return memories, nil
}

// Save uses the spelling of a place that the group already has.
func (r *MemoryRepository) Save(ctx context.Context, groupID, expenseID, place, note string) error {
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO memories (expense_id, group_id, place, note)
		VALUES ($1::varchar, $2::varchar, COALESCE((SELECT place FROM memories WHERE group_id = $2::varchar AND LOWER(place) = LOWER($3::text) AND expense_id <> $1::varchar LIMIT 1), $3::text), $4)
		ON CONFLICT (expense_id) DO UPDATE SET place = EXCLUDED.place, note = EXCLUDED.note`, expenseID, groupID, place, note)
	if err != nil {
		return fmt.Errorf("saving memory: %w", err)
	}
	return nil
}

// AddPhoto reports false when the bill or the group has enough of them.
func (r *MemoryRepository) AddPhoto(ctx context.Context, groupID, expenseID string, photo models.MemoryPhoto, perBill, perGroup int) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `
		INSERT INTO memory_photos (id, expense_id, group_id, user_id) SELECT $1, $2::varchar, $3::varchar, $4
		WHERE (SELECT COUNT(*) FROM memory_photos WHERE expense_id = $2::varchar) < $5
		  AND (SELECT COUNT(*) FROM memory_photos WHERE group_id = $3::varchar) < $6`, photo.ID, expenseID, groupID, photo.UserID, perBill, perGroup)
	if err != nil {
		return false, fmt.Errorf("adding photo: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// DeletePhoto reports false when the bill has no such photo.
func (r *MemoryRepository) DeletePhoto(ctx context.Context, expenseID, photoID string) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `DELETE FROM memory_photos WHERE id = $1 AND expense_id = $2`, photoID, expenseID)
	if err != nil {
		return false, fmt.Errorf("deleting photo: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
