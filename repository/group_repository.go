package repository

import (
	"context"
	"fmt"
	"slices"
	"time"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

type GroupRepository interface {
	GetByID(ctx context.Context, id string) (*models.Group, error)
	GetByUserID(ctx context.Context, userID string) ([]models.Group, error)
	GetGroupsWithLastActivity(ctx context.Context, userID string) ([]models.DashboardGroup, error)
	Create(ctx context.Context, group *models.Group) error
	Update(ctx context.Context, groupID, name string, groupType models.GroupType) error
	UpdateAvatarURL(ctx context.Context, groupID string, avatarURL string) error
	UpdateDefaultCurrency(ctx context.Context, groupID string, currency string) error
	SetDefaultSplit(ctx context.Context, groupID string, split *models.DefaultSplit) error
	GetCouples(ctx context.Context, groupIDs []string) (map[string][][]string, error)
	SetCouples(ctx context.Context, groupID string, couples [][]string) error
	GetBudget(ctx context.Context, groupID string) (*models.Budget, error)
	SetBudget(ctx context.Context, groupID string, budget *models.Budget) error
	GetTripAnswer(ctx context.Context, groupID string) (isOver bool, answeredAt time.Time, err error)
	SetTripAnswer(ctx context.Context, groupID string, isOver bool) error
	GetShownStory(ctx context.Context, groupID string) (from, to string, shownAt time.Time, err error)
	ShowStory(ctx context.Context, groupID, from, to string) error
	Lock(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
	AddMember(ctx context.Context, groupID, userID string) error
	RemoveMember(ctx context.Context, groupID, userID string, wasThrownOut bool) error
	GetMembers(ctx context.Context, groupID string) ([]models.User, error)
	IsMember(ctx context.Context, groupID, userID string) (bool, error)
	GetCommonGroups(ctx context.Context, userID1, userID2 string) ([]models.Group, error)
	GetGroupsDetailedByUserID(ctx context.Context, userID string) ([]models.Group, error)
	WithTx(tx database.Querier) GroupRepository
}

type groupRepository struct {
	db *database.DB
	tx database.Querier
}

func NewGroupRepository(db *database.DB) GroupRepository {
	return &groupRepository{db: db}
}

func (r *groupRepository) WithTx(tx database.Querier) GroupRepository {
	return &groupRepository{db: r.db, tx: tx}
}

func (r *groupRepository) getQuerier() database.Querier {
	if r.tx != nil {
		return r.tx
	}
	return r.db.Pool
}

func (r *groupRepository) GetByID(ctx context.Context, id string) (*models.Group, error) {
	var group models.Group
	query := `SELECT id, name, type, is_type_picked, default_currency, avatar_url, default_split, created_at, updated_at FROM groups WHERE id = $1`

	err := r.getQuerier().QueryRow(ctx, query, id).Scan(
		&group.ID, &group.Name, &group.Type, &group.IsTypePicked, &group.DefaultCurrency, &group.AvatarURL, &group.DefaultSplit, &group.CreatedAt, &group.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("getting group by id: %w", err)
	}

	members, err := r.GetMembers(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting group members: %w", err)
	}
	group.Members = members

	return &group, nil
}

func (r *groupRepository) GetByUserID(ctx context.Context, userID string) ([]models.Group, error) {
	query := `SELECT 
	          g.id, 
	          g.name, 
	          g.type, 
	          g.default_currency,
	          g.avatar_url,
	          g.created_at, 
	          g.updated_at
	          FROM groups g
	          INNER JOIN group_members gm ON g.id = gm.group_id
	          WHERE gm.user_id = $1
	          ORDER BY g.updated_at DESC`

	rows, err := r.getQuerier().Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("getting groups by user id: %w", err)
	}
	defer rows.Close()

	var groups []models.Group
	groupIDs := make([]string, 0)
	groupMap := make(map[string]*models.Group)

	for rows.Next() {
		var group models.Group
		if err := rows.Scan(&group.ID, &group.Name, &group.Type, &group.DefaultCurrency, &group.AvatarURL, &group.CreatedAt, &group.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scanning group: %w", err)
		}
		group.Members = []models.User{}
		groups = append(groups, group)
		groupIDs = append(groupIDs, group.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	if len(groupIDs) == 0 {
		return []models.Group{}, nil
	}

	for i := range groups {
		groupMap[groups[i].ID] = &groups[i]
	}

	memberQuery := `SELECT u.id, COALESCE(u.email, ''), u.name, u.avatar_url, u.is_placeholder, u.claimed_by, u.claimed_at, u.created_at, u.updated_at, gm.group_id
	          FROM users u
	          INNER JOIN group_members gm ON u.id = gm.user_id
	          WHERE gm.group_id = ANY($1)`

	mRows, err := r.getQuerier().Query(ctx, memberQuery, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("getting batch members: %w", err)
	}
	defer mRows.Close()

	for mRows.Next() {
		var user models.User
		var groupID string
		var email string
		if err := mRows.Scan(
			&user.ID, &email, &user.Name, &user.AvatarURL, &user.IsPlaceholder,
			&user.ClaimedBy, &user.ClaimedAt, &user.CreatedAt, &user.UpdatedAt, &groupID,
		); err != nil {
			return nil, fmt.Errorf("scanning member: %w", err)
		}
		user.Email = email
		if g, ok := groupMap[groupID]; ok {
			g.Members = append(g.Members, user)
			g.MemberCount++
		}
	}
	if err := mRows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return groups, nil
}

func (r *groupRepository) Create(ctx context.Context, group *models.Group) error {
	groupType := group.Type
	if groupType == "" {
		groupType = models.GroupTypeOther
	}

	query := `INSERT INTO groups (id, name, type, default_currency, is_type_picked, created_at, updated_at)
	          VALUES ($1, $2, $3, $4, $5, NOW(), NOW())`

	_, err := r.getQuerier().Exec(ctx, query, group.ID, group.Name, groupType, group.DefaultCurrency, group.IsTypePicked)
	if err != nil {
		return fmt.Errorf("creating group: %w", err)
	}
	return nil
}

// Update only touches what is given, so that a new name and a new type at the same moment both stay.
func (r *groupRepository) Update(ctx context.Context, groupID, name string, groupType models.GroupType) error {
	query := `UPDATE groups SET name = COALESCE(NULLIF($2, ''), name), type = COALESCE(NULLIF($3, ''), type),
	          is_type_picked = is_type_picked OR $3 <> '', updated_at = NOW() WHERE id = $1`

	_, err := r.getQuerier().Exec(ctx, query, groupID, name, string(groupType))
	if err != nil {
		return fmt.Errorf("updating group: %w", err)
	}
	return nil
}

func (r *groupRepository) UpdateAvatarURL(ctx context.Context, groupID string, avatarURL string) error {
	query := `UPDATE groups SET avatar_url = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.getQuerier().Exec(ctx, query, avatarURL, groupID)
	if err != nil {
		return fmt.Errorf("updating group avatar: %w", err)
	}
	return nil
}

func (r *groupRepository) UpdateDefaultCurrency(ctx context.Context, groupID string, currency string) error {
	query := `UPDATE groups SET default_currency = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.getQuerier().Exec(ctx, query, currency, groupID)
	if err != nil {
		return fmt.Errorf("updating group default currency: %w", err)
	}
	return nil
}

// Lock holds back other settlements, new expenses and changes of members in the group until the
// transaction ends.
func (r *groupRepository) Lock(ctx context.Context, id string) error {
	if _, err := r.getQuerier().Exec(ctx, `SELECT 1 FROM groups WHERE id = $1 FOR UPDATE`, id); err != nil {
		return fmt.Errorf("locking group: %w", err)
	}
	return nil
}

func (r *groupRepository) Delete(ctx context.Context, id string) error {
	// Messages outlive a deleted expense, so that it can be put back, but not its group.
	if _, err := r.getQuerier().Exec(ctx, `
		DELETE FROM comments WHERE expense_id IN (
			SELECT id FROM expenses WHERE group_id = $1 UNION SELECT expense_id FROM expense_history WHERE group_id = $1
		)`, id); err != nil {
		return fmt.Errorf("deleting messages: %w", err)
	}
	query := `DELETE FROM groups WHERE id = $1`

	_, err := r.getQuerier().Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("deleting group: %w", err)
	}
	return nil
}

func (r *groupRepository) AddMember(ctx context.Context, groupID, userID string) error {
	query := `INSERT INTO group_members (group_id, user_id, created_at)
	          VALUES ($1, $2, NOW())
	          ON CONFLICT (group_id, user_id) DO NOTHING`

	_, err := r.getQuerier().Exec(ctx, query, groupID, userID)
	if err != nil {
		return fmt.Errorf("adding member to group: %w", err)
	}
	return nil
}

// RemoveMember also takes back what the person had on the open tab. Someone who was thrown out
// knows the group's link, so it stops working. Must run in a transaction.
func (r *groupRepository) RemoveMember(ctx context.Context, groupID, userID string, wasThrownOut bool) error {
	// Waits for taps that are being saved, so that those are taken back too.
	if _, err := r.getQuerier().Exec(ctx, `SELECT 1 FROM tabs WHERE group_id = $1 AND closed_at IS NULL FOR UPDATE`, groupID); err != nil {
		return fmt.Errorf("locking tab: %w", err)
	}
	queries := []string{
		`UPDATE groups SET couples = COALESCE((SELECT jsonb_agg(pair) FROM jsonb_array_elements(couples) pair WHERE NOT pair ? $2), '[]') WHERE id = $1`,
		`UPDATE tab_taps SET removed_by = 'left:' || id, removed_at = NOW()
		 WHERE user_id = $2 AND removed_by IS NULL AND tab_id IN (SELECT id FROM tabs WHERE group_id = $1 AND closed_at IS NULL)`,
		`DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`,
	}
	if wasThrownOut {
		queries = append(queries, `UPDATE groups SET link_code = NULL WHERE id = $1 AND EXISTS (SELECT 1 FROM users WHERE id = $2 AND NOT is_placeholder)`)
	}
	for _, query := range queries {
		if _, err := r.getQuerier().Exec(ctx, query, groupID, userID); err != nil {
			return fmt.Errorf("removing member from group: %w", err)
		}
	}
	return nil
}

func (r *groupRepository) GetMembers(ctx context.Context, groupID string) ([]models.User, error) {
	query := `SELECT u.id, COALESCE(u.email, ''), u.name, u.avatar_url, u.is_placeholder, u.claimed_by, u.claimed_at, u.created_at, u.updated_at
	          FROM users u
	          INNER JOIN group_members gm ON u.id = gm.user_id
	          WHERE gm.group_id = $1 ORDER BY gm.created_at, u.id`

	rows, err := r.getQuerier().Query(ctx, query, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting group members: %w", err)
	}
	defer rows.Close()

	var members []models.User
	for rows.Next() {
		var user models.User
		if err := rows.Scan(
			&user.ID, &user.Email, &user.Name, &user.AvatarURL, &user.IsPlaceholder,
			&user.ClaimedBy, &user.ClaimedAt, &user.CreatedAt, &user.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning member: %w", err)
		}
		members = append(members, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return members, nil
}

func (r *groupRepository) IsMember(ctx context.Context, groupID, userID string) (bool, error) {
	var exists bool
	query := `SELECT EXISTS(SELECT 1 FROM group_members WHERE group_id = $1 AND user_id = $2)`

	err := r.getQuerier().QueryRow(ctx, query, groupID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("checking membership: %w", err)
	}
	return exists, nil
}

// SetDefaultSplit clears it when the split is nil.
func (r *groupRepository) SetDefaultSplit(ctx context.Context, groupID string, split *models.DefaultSplit) error {
	query := `UPDATE groups SET default_split = $1 WHERE id = $2`
	if _, err := r.getQuerier().Exec(ctx, query, split, groupID); err != nil {
		return fmt.Errorf("setting default split: %w", err)
	}
	return nil
}

// GetCouples only has an entry for groups with couples.
func (r *groupRepository) GetCouples(ctx context.Context, groupIDs []string) (map[string][][]string, error) {
	rows, err := r.getQuerier().Query(ctx, `
		SELECT id, couples, ARRAY(SELECT m.user_id FROM group_members m JOIN users u ON u.id = m.user_id WHERE m.group_id = g.id AND (u.is_placeholder OR u.email IS NOT NULL))::TEXT[] FROM groups g WHERE id = ANY($1) AND couples <> '[]'`, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("getting couples: %w", err)
	}
	couples := map[string][][]string{}
	var id string
	var pairs [][]string
	var free []string
	if _, err := pgx.ForEachRow(rows, []any{&id, &pairs, &free}, func() error {
		for _, pair := range pairs {
			// Money must never go to someone who has left or deleted their account, or to one person in two couples. Someone
			// who joined as their partner's guest is not a couple any more either.
			if len(pair) == 2 && pair[0] != pair[1] && slices.Contains(free, pair[0]) && slices.Contains(free, pair[1]) {
				couples[id] = append(couples[id], pair)
				free = slices.DeleteFunc(free, func(member string) bool { return slices.Contains(pair, member) })
			}
		}
		pairs = nil
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading couples: %w", err)
	}
	return couples, nil
}

func (r *groupRepository) SetCouples(ctx context.Context, groupID string, couples [][]string) error {
	if couples == nil {
		couples = [][]string{}
	}
	if _, err := r.getQuerier().Exec(ctx, `UPDATE groups SET couples = $1 WHERE id = $2`, couples, groupID); err != nil {
		return fmt.Errorf("saving couples: %w", err)
	}
	return nil
}

// GetBudget returns nil when the group has none.
func (r *groupRepository) GetBudget(ctx context.Context, groupID string) (*models.Budget, error) {
	var budget *models.Budget
	if err := r.getQuerier().QueryRow(ctx, `SELECT budget FROM groups WHERE id = $1`, groupID).Scan(&budget); err != nil {
		return nil, fmt.Errorf("getting budget: %w", err)
	}
	return budget, nil
}

// SetBudget clears it when the budget is nil.
func (r *groupRepository) SetBudget(ctx context.Context, groupID string, budget *models.Budget) error {
	if _, err := r.getQuerier().Exec(ctx, `UPDATE groups SET budget = $1 WHERE id = $2`, budget, groupID); err != nil {
		return fmt.Errorf("setting budget: %w", err)
	}
	return nil
}

// GetTripAnswer returns a zero time when nobody has answered.
func (r *groupRepository) GetTripAnswer(ctx context.Context, groupID string) (isOver bool, answeredAt time.Time, err error) {
	query := `SELECT COALESCE(trip_over, false), COALESCE(trip_answered_at, '0001-01-01'::timestamptz) FROM groups WHERE id = $1`
	if err := r.getQuerier().QueryRow(ctx, query, groupID).Scan(&isOver, &answeredAt); err != nil {
		return false, time.Time{}, fmt.Errorf("getting trip answer: %w", err)
	}
	return isOver, answeredAt, nil
}

func (r *groupRepository) SetTripAnswer(ctx context.Context, groupID string, isOver bool) error {
	query := `UPDATE groups SET trip_over = $1, trip_answered_at = NOW() WHERE id = $2`
	if _, err := r.getQuerier().Exec(ctx, query, isOver, groupID); err != nil {
		return fmt.Errorf("setting trip answer: %w", err)
	}
	return nil
}

// GetShownStory returns a zero time when nobody has shown one.
func (r *groupRepository) GetShownStory(ctx context.Context, groupID string) (from, to string, shownAt time.Time, err error) {
	query := `SELECT COALESCE(story_from, ''), COALESCE(story_to, ''), COALESCE(story_shown_at, '0001-01-01'::timestamptz) FROM groups WHERE id = $1`
	if err := r.getQuerier().QueryRow(ctx, query, groupID).Scan(&from, &to, &shownAt); err != nil {
		return "", "", time.Time{}, fmt.Errorf("getting shown story: %w", err)
	}
	return from, to, shownAt, nil
}

func (r *groupRepository) ShowStory(ctx context.Context, groupID, from, to string) error {
	query := `UPDATE groups SET story_from = $1, story_to = $2, story_shown_at = NOW() WHERE id = $3`
	if _, err := r.getQuerier().Exec(ctx, query, from, to, groupID); err != nil {
		return fmt.Errorf("showing story: %w", err)
	}
	return nil
}

func (r *groupRepository) GetGroupsWithLastActivity(ctx context.Context, userID string) ([]models.DashboardGroup, error) {
	query := `SELECT 
	          g.id, 
	          g.name,
	          g.avatar_url,
	          g.default_currency,
	          COALESCE(MAX(e.created_at), g.updated_at) as last_activity_at,
	          -- Being even in the middle of a trip, or before the first bill, is not the end.
	          COALESCE(MAX(e.created_at) FILTER (WHERE e.category = 'EXPENSE') < NOW() - INTERVAL '7 days', false) as is_quiet
	          FROM groups g
	          INNER JOIN group_members gm ON g.id = gm.group_id
	          LEFT JOIN expenses e ON g.id = e.group_id
	          WHERE gm.user_id = $1
	          GROUP BY g.id, g.name, g.avatar_url, g.default_currency, g.updated_at
	          ORDER BY last_activity_at DESC`

	rows, err := r.getQuerier().Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("getting groups with last activity: %w", err)
	}
	defer rows.Close()

	var groups []models.DashboardGroup
	for rows.Next() {
		var group models.DashboardGroup
		if err := rows.Scan(&group.ID, &group.Name, &group.AvatarURL, &group.Currency, &group.LastActivityAt, &group.IsSettled); err != nil {
			return nil, fmt.Errorf("scanning group: %w", err)
		}
		groups = append(groups, group)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return groups, nil
}

func (r *groupRepository) GetGroupsDetailedByUserID(ctx context.Context, userID string) ([]models.Group, error) {
	query := `
		WITH user_groups AS (
			SELECT group_id FROM group_members WHERE user_id = $1
		)
		SELECT 
			g.id as g_id, g.name as g_name, g.type as g_type, g.default_currency as g_default_currency, g.avatar_url as g_avatar_url,
			g.created_at as g_created_at, g.updated_at as g_updated_at,
			u.id as u_id, COALESCE(u.email, '') as u_email, u.name as u_name, 
			u.avatar_url as u_avatar_url, u.is_placeholder as u_is_placeholder,
			u.claimed_by as u_claimed_by, u.claimed_at as u_claimed_at,
			u.created_at as u_created_at, u.updated_at as u_updated_at
		FROM groups g
		JOIN group_members gm ON g.id = gm.group_id
		JOIN users u ON gm.user_id = u.id
		WHERE g.id IN (SELECT group_id FROM user_groups)
		ORDER BY g.updated_at DESC, u.name ASC
	`

	rows, err := r.getQuerier().Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("getting groups detailed: %w", err)
	}
	defer rows.Close()

	groupMap := make(map[string]*models.Group)
	var groupOrder []string

	for rows.Next() {
		var gID, gName, gType, gCurrency, uID, uEmail, uName string
		var gAvatarURL, uAvatarURL, uClaimedBy *string
		var gCreatedAt, gUpdatedAt, uCreatedAt, uUpdatedAt time.Time
		var uClaimedAt *time.Time
		var uIsPlaceholder bool

		if err := rows.Scan(
			&gID, &gName, &gType, &gCurrency, &gAvatarURL, &gCreatedAt, &gUpdatedAt,
			&uID, &uEmail, &uName, &uAvatarURL, &uIsPlaceholder,
			&uClaimedBy, &uClaimedAt, &uCreatedAt, &uUpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning detailed group: %w", err)
		}

		group, exists := groupMap[gID]
		if !exists {
			group = &models.Group{
				ID:        gID,
				Name:      gName,
				Type:      models.GroupType(gType),
				AvatarURL: gAvatarURL,
				CreatedAt: gCreatedAt,
				UpdatedAt: gUpdatedAt,
				Members:   []models.User{},

				DefaultCurrency: gCurrency,
			}
			groupMap[gID] = group
			groupOrder = append(groupOrder, gID)
		}

		group.Members = append(group.Members, models.User{
			ID:            uID,
			Email:         uEmail,
			Name:          uName,
			AvatarURL:     uAvatarURL,
			IsPlaceholder: uIsPlaceholder,
			ClaimedBy:     uClaimedBy,
			ClaimedAt:     uClaimedAt,
			CreatedAt:     uCreatedAt,
			UpdatedAt:     uUpdatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	result := make([]models.Group, 0, len(groupOrder))
	for _, id := range groupOrder {
		g := groupMap[id]
		g.MemberCount = len(g.Members)
		result = append(result, *g)
	}

	return result, nil
}

func (r *groupRepository) GetCommonGroups(ctx context.Context, userID1, userID2 string) ([]models.Group, error) {
	query := `
		SELECT g.id, g.name, g.avatar_url, g.created_at, g.updated_at, g.type
		FROM groups g
		JOIN group_members gm1 ON g.id = gm1.group_id
		JOIN group_members gm2 ON g.id = gm2.group_id
		WHERE gm1.user_id = $1 AND gm2.user_id = $2
	`
	rows, err := r.db.Pool.Query(ctx, query, userID1, userID2)
	if err != nil {
		return nil, fmt.Errorf("getting common groups: %w", err)
	}
	defer rows.Close()

	var groups []models.Group
	for rows.Next() {
		var g models.Group
		if err := rows.Scan(&g.ID, &g.Name, &g.AvatarURL, &g.CreatedAt, &g.UpdatedAt, &g.Type); err != nil {
			return nil, fmt.Errorf("scanning group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return groups, nil
}
