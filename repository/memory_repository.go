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

// Save changes only what is given, and with onlyFirst nothing that is there already. It uses the spelling of a
// place that the group already has.
func (r *MemoryRepository) Save(ctx context.Context, groupID, expenseID string, place, note *string, onlyFirst bool) error {
	_, err := r.db.Pool.Exec(ctx, `
		WITH known AS (SELECT place FROM memories WHERE group_id = $2::varchar AND LOWER(place) = LOWER($3::text) AND expense_id <> $1::varchar LIMIT 1),
		new AS (SELECT COALESCE((SELECT place FROM known), $3::text) AS place)
		INSERT INTO memories (expense_id, group_id, place, note)
		SELECT $1::varchar, $2::varchar, COALESCE(new.place, ''), COALESCE($4::text, '') FROM new
		ON CONFLICT (expense_id) DO UPDATE SET
			place = CASE WHEN $3::text IS NULL THEN memories.place ELSE EXCLUDED.place END,
			note = COALESCE($4::text, memories.note)
		WHERE NOT $5`, expenseID, groupID, place, note, onlyFirst)
	if err != nil {
		return fmt.Errorf("saving memory: %w", err)
	}
	return nil
}

// Receipts returns the name of the photo of every scanned bill. A photo belongs to the group where it was
// first put on a bill, also when that bill is deleted by now. Anywhere else it is left out, so that nobody gets to see it by
// naming it in a bill of their own.
func (r *MemoryRepository) Receipts(ctx context.Context, groupID, bucket string) (map[string]string, error) {
	rows, err := r.db.Pool.Query(ctx, `
		WITH used AS (
			SELECT group_id, created_at, after->>'receipt_image_url' AS url FROM expense_history
			-- What was there before the first thing we know about a bill is older than anything in the history.
			UNION ALL SELECT group_id, CASE WHEN EXISTS (SELECT 1 FROM expense_history f WHERE f.expense_id = h.expense_id AND f.created_at < h.created_at)
				THEN created_at ELSE '-infinity' END, before->>'receipt_image_url' FROM expense_history h
			-- Only bills from before there was a history. For others, the photo can be newer than the bill.
			UNION ALL SELECT group_id, created_at, receipt_image_url FROM expenses e
				WHERE NOT EXISTS (SELECT 1 FROM expense_history h WHERE h.expense_id = e.id AND h.after->>'receipt_image_url' = e.receipt_image_url)
		), photos AS (SELECT group_id, created_at, substring(url FROM $2) AS name FROM used)
		SELECT id, name FROM (SELECT id, created_at, substring(receipt_image_url FROM $2) AS name FROM expenses WHERE group_id = $1) e
		WHERE name IS NOT NULL AND (SELECT p.group_id FROM photos p WHERE p.name = e.name ORDER BY p.created_at LIMIT 1) = $1`,
		groupID, `^https?://[^?#]+/object/public/`+bucket+`/([A-Za-z0-9_-]+)$`)
	if err != nil {
		return nil, fmt.Errorf("getting receipts: %w", err)
	}
	receipts := map[string]string{}
	var id, url string
	if _, err := pgx.ForEachRow(rows, []any{&id, &url}, func() error {
		receipts[id] = url
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading receipts: %w", err)
	}
	return receipts, nil
}

// AddPhoto reports false when the bill or the group has enough of them.
func (r *MemoryRepository) AddPhoto(ctx context.Context, groupID, expenseID string, photo models.MemoryPhoto, perBill, perGroup int) (isAdded bool, err error) {
	err = r.db.WithTx(ctx, func(q database.Querier) error {
		// One at a time, or photos that arrive together would all still see room.
		if _, err := q.Exec(ctx, `SELECT 1 FROM groups WHERE id = $1 FOR UPDATE`, groupID); err != nil {
			return fmt.Errorf("locking group: %w", err)
		}
		tag, err := q.Exec(ctx, `
			INSERT INTO memory_photos (id, expense_id, group_id, user_id) SELECT $1, $2::varchar, $3::varchar, $4
			WHERE (SELECT COUNT(*) FROM memory_photos WHERE expense_id = $2::varchar) < $5
			  AND (SELECT COUNT(*) FROM memory_photos WHERE group_id = $3::varchar) < $6`, photo.ID, expenseID, groupID, photo.UserID, perBill, perGroup)
		if err != nil {
			return fmt.Errorf("adding photo: %w", err)
		}
		isAdded = tag.RowsAffected() == 1
		return nil
	})
	return isAdded, err
}

// DeletePhoto reports false when the bill has no such photo.
func (r *MemoryRepository) DeletePhoto(ctx context.Context, expenseID, photoID string) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `DELETE FROM memory_photos WHERE id = $1 AND expense_id = $2`, photoID, expenseID)
	if err != nil {
		return false, fmt.Errorf("deleting photo: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
