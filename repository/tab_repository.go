package repository

import (
	"context"
	"errors"
	"fmt"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

// Taps are only ever marked as removed, so neither count goes down.
const tabVersion = `SELECT COUNT(*) + COUNT(removed_by) FROM tab_taps WHERE tab_id = $1`

type TabRepository struct {
	db *database.DB
}

func NewTabRepository(db *database.DB) *TabRepository {
	return &TabRepository{db: db}
}

// OpenID returns an empty ID when the group has no open tab.
func (r *TabRepository) OpenID(ctx context.Context, groupID string) (id string, err error) {
	err = r.db.Pool.QueryRow(ctx, `SELECT id FROM tabs WHERE group_id = $1 AND closed_at IS NULL`, groupID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("finding open tab: %w", err)
	}
	return id, nil
}

// Open starts a tab with the given tiles, unless someone else just did.
func (r *TabRepository) Open(ctx context.Context, groupID, id string, tiles []models.TabTile) error {
	return r.db.WithTx(ctx, func(q database.Querier) error {
		tag, err := q.Exec(ctx, `INSERT INTO tabs (id, group_id) VALUES ($1, $2) ON CONFLICT (group_id) WHERE closed_at IS NULL DO NOTHING`, id, groupID)
		if err != nil {
			return fmt.Errorf("opening tab: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		for _, tile := range tiles {
			if _, err := q.Exec(ctx, `INSERT INTO tab_tiles (id, tab_id, name, emoji, kind) VALUES ($1, $2, $3, $4, $5)`, tile.ID, id, tile.Name, tile.Emoji, tile.Kind); err != nil {
				return fmt.Errorf("adding tile: %w", err)
			}
		}
		return nil
	})
}

// FavouriteTiles returns what the group had on earlier tabs, most popular first.
func (r *TabRepository) FavouriteTiles(ctx context.Context, groupID string, most int) ([]models.TabTile, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT MIN(t.name), MIN(t.emoji), MIN(t.kind) FROM tabs b
		JOIN tab_tiles t ON t.tab_id = b.id JOIN tab_taps p ON p.tile_id = t.id
		WHERE b.group_id = $1 AND b.closed_at IS NOT NULL AND p.removed_by IS NULL
		GROUP BY LOWER(t.name) ORDER BY COUNT(*) DESC, LOWER(t.name) LIMIT $2`, groupID, most)
	if err != nil {
		return nil, fmt.Errorf("getting favourite tiles: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (tile models.TabTile, err error) {
		err = row.Scan(&tile.Name, &tile.Emoji, &tile.Kind)
		return tile, err
	})
}

func (r *TabRepository) Get(ctx context.Context, id string, latest int) (*models.Tab, error) {
	tab := &models.Tab{ID: id}
	if err := r.db.Pool.QueryRow(ctx, `SELECT opened_at FROM tabs WHERE id = $1`, id).Scan(&tab.OpenedAt); err != nil {
		return nil, fmt.Errorf("getting tab: %w", err)
	}
	// Before the counts: a tap in between then makes this version outdated, and never the counts.
	if err := r.db.Pool.QueryRow(ctx, tabVersion, id).Scan(&tab.Version); err != nil {
		return nil, fmt.Errorf("getting tab version: %w", err)
	}
	rows, err := r.db.Pool.Query(ctx, `
		SELECT t.id, t.name, t.emoji, t.kind, COALESCE(c.counts, '{}'), t.is_shared FROM tab_tiles t
		LEFT JOIN (
			SELECT tile_id, jsonb_object_agg(user_id, n) counts
			-- A shared tile is one plate: whoever is on it is on it once, however often they tapped.
			FROM (SELECT p.tile_id, p.user_id, CASE WHEN bool_or(s.is_shared) THEN 1 ELSE COUNT(*) END n FROM tab_taps p JOIN tab_tiles s ON s.id = p.tile_id
				WHERE p.tab_id = $1 AND p.removed_by IS NULL GROUP BY p.tile_id, p.user_id) x GROUP BY tile_id
		) c ON c.tile_id = t.id
		WHERE t.tab_id = $1 ORDER BY t.created_at, t.id`, id)
	if err != nil {
		return nil, fmt.Errorf("getting tiles: %w", err)
	}
	if tab.Tiles, err = pgx.CollectRows(rows, pgx.RowToStructByPos[models.TabTile]); err != nil {
		return nil, fmt.Errorf("reading tiles: %w", err)
	}
	rows, err = r.db.Pool.Query(ctx, `SELECT id, tile_id, user_id FROM tab_taps WHERE tab_id = $1 AND removed_by IS NULL ORDER BY created_at DESC LIMIT $2`, id, latest)
	if err != nil {
		return nil, fmt.Errorf("getting taps: %w", err)
	}
	if tab.Latest, err = pgx.CollectRows(rows, pgx.RowToStructByPos[models.TabTap]); err != nil {
		return nil, fmt.Errorf("reading taps: %w", err)
	}
	rows, err = r.db.Pool.Query(ctx, `
		SELECT DISTINCT split_part(id, ':', 1) FROM tab_taps WHERE tab_id = $1 AND created_at > NOW() - INTERVAL '3 minutes'
		UNION SELECT DISTINCT split_part(removed_by, ':', 1) FROM tab_taps WHERE tab_id = $1 AND removed_at > NOW() - INTERVAL '3 minutes'`, id)
	if err != nil {
		return nil, fmt.Errorf("getting recent changes: %w", err)
	}
	if tab.Recent, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return nil, fmt.Errorf("reading recent changes: %w", err)
	}
	return tab, nil
}

// AddTile also gives one to each person, together with the tile, so that a lost connection never
// leaves it on the tab with nobody having ordered it. Repeating a request changes nothing. It
// reports false when the tab is full or closed.
func (r *TabRepository) AddTile(ctx context.Context, tabID string, tile models.TabTile, userIDs []string, mostTiles, mostTaps int) (isAdded bool, err error) {
	err = r.db.WithTx(ctx, func(q database.Querier) error {
		if isOpen, err := lockOpenTab(ctx, q, tabID); err != nil || !isOpen {
			return err
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO tab_tiles (id, tab_id, name, emoji, kind, is_shared) SELECT $1, $2::varchar, $3, $4, $6, $7
			WHERE (SELECT COUNT(*) FROM tab_tiles WHERE tab_id = $2::varchar) < $5
			ON CONFLICT (id) DO NOTHING`, tile.ID, tabID, tile.Name, tile.Emoji, mostTiles, tile.Kind, tile.IsShared); err != nil {
			return fmt.Errorf("adding tile: %w", err)
		}
		if len(userIDs) > 0 {
			isOrdered, err := insertTaps(ctx, q, tabID, tile.ID, tile.ID, userIDs, mostTaps)
			if err == nil && !isOrdered {
				err = errNotOrdered
			}
			isAdded = err == nil
			return err
		}
		return q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tab_tiles WHERE id = $1 AND tab_id = $2)`, tile.ID, tabID).Scan(&isAdded)
	})
	if errors.Is(err, errNotOrdered) {
		return false, nil
	}
	return isAdded, err
}

// errNotOrdered takes a new tile back when nobody could order it.
var errNotOrdered = errors.New("not ordered")

// lockOpenTab waits for an expense that is closing the tab, so that nothing can slip in unseen.
func lockOpenTab(ctx context.Context, q database.Querier, tabID string) (bool, error) {
	tag, err := q.Exec(ctx, `SELECT 1 FROM tabs WHERE id = $1 AND closed_at IS NULL FOR SHARE`, tabID)
	if err != nil {
		return false, fmt.Errorf("locking tab: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func insertTaps(ctx context.Context, q database.Querier, tabID, id, tileID string, userIDs []string, most int) (bool, error) {
	// Looks at the members again, because a guest's place can have been taken in the meantime.
	tag, err := q.Exec(ctx, `
		INSERT INTO tab_taps (id, tab_id, tile_id, user_id)
		SELECT $1::varchar || ':' || m.user_id, b.id, $3::varchar, m.user_id
		FROM tabs b JOIN group_members m ON m.group_id = b.group_id AND m.user_id = ANY($4::varchar[])
		WHERE b.id = $2::varchar
		  AND EXISTS (SELECT 1 FROM tab_tiles WHERE id = $3::varchar AND tab_id = $2::varchar)
		  AND (SELECT COUNT(*) FROM tab_taps WHERE tab_id = $2::varchar) < $5
		ON CONFLICT (id) DO UPDATE SET user_id = tab_taps.user_id`, id, tabID, tileID, userIDs, most)
	if err != nil {
		return false, fmt.Errorf("adding taps: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// Tap adds one of the tile for each person. The IDs are made from the given one, so repeating a
// request changes nothing. It reports false when the tab is full or closed, or the tile is not on it.
func (r *TabRepository) Tap(ctx context.Context, tabID, id, tileID string, userIDs []string, most int) (isAdded bool, err error) {
	err = r.db.WithTx(ctx, func(q database.Querier) error {
		if isOpen, err := lockOpenTab(ctx, q, tabID); err != nil || !isOpen {
			return err
		}
		isAdded, err = insertTaps(ctx, q, tabID, id, tileID, userIDs, most)
		return err
	})
	return isAdded, err
}

// Untap takes back the last one of the tile for each person, or takes them off a shared plate. Repeating a request changes nothing.
func (r *TabRepository) Untap(ctx context.Context, tabID, id, tileID string, userIDs []string) error {
	return r.db.WithTx(ctx, func(q database.Querier) error {
		// One at a time, so that a repeated request sees what the first one did.
		if _, err := q.Exec(ctx, `SELECT 1 FROM tabs WHERE id = $1 FOR UPDATE`, tabID); err != nil {
			return fmt.Errorf("locking tab: %w", err)
		}
		_, err := q.Exec(ctx, `
			UPDATE tab_taps t SET removed_by = $2::varchar || ':' || t.user_id, removed_at = NOW()
			WHERE t.id IN (
				SELECT id FROM (
					SELECT p.id, s.is_shared, ROW_NUMBER() OVER (PARTITION BY p.user_id ORDER BY p.created_at DESC, p.id) AS n
					FROM tab_taps p JOIN tab_tiles s ON s.id = p.tile_id
					WHERE p.tab_id = $1 AND p.tile_id = $3 AND p.user_id = ANY($4) AND p.removed_by IS NULL
				) x WHERE n = 1 OR is_shared
			) AND NOT EXISTS (SELECT 1 FROM tab_taps d WHERE d.tab_id = $1 AND d.removed_by = $2::varchar || ':' || t.user_id)`, tabID, id, tileID, userIDs)
		if err != nil {
			return fmt.Errorf("removing taps: %w", err)
		}
		return nil
	})
}

func (r *TabRepository) Close(ctx context.Context, groupID, id string) error {
	if _, err := r.db.Pool.Exec(ctx, `UPDATE tabs SET closed_at = NOW() WHERE id = $1 AND group_id = $2 AND closed_at IS NULL`, id, groupID); err != nil {
		return fmt.Errorf("closing tab: %w", err)
	}
	return nil
}
