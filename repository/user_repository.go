package repository

import (
	"context"
	"fmt"

	"unwise-backend/database"
	"unwise-backend/models"
)

type UserRepository interface {
	GetByID(ctx context.Context, id string) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	GetKnown(ctx context.Context, userID, id string) (*models.User, error)
	Create(ctx context.Context, user *models.User) error
	Update(ctx context.Context, user *models.User) error
	UpdateAvatarURL(ctx context.Context, userID string, avatarURL string) error
	Anonymize(ctx context.Context, id string) error
	Search(ctx context.Context, userID, query string) ([]models.User, error)
	GetUnclaimedPlaceholders(ctx context.Context, userID string) ([]models.User, error)
	ClaimPlaceholder(ctx context.Context, placeholderID, targetID, requesterID string) (bool, error)
	WithTx(tx database.Querier) UserRepository
}

type userRepository struct {
	db *database.DB
	tx database.Querier
}

func NewUserRepository(db *database.DB) UserRepository {
	return &userRepository{db: db}
}

func (r *userRepository) WithTx(tx database.Querier) UserRepository {
	return &userRepository{db: r.db, tx: tx}
}

func (r *userRepository) getQuerier() database.Querier {
	if r.tx != nil {
		return r.tx
	}
	return r.db.Pool
}

func (r *userRepository) GetByID(ctx context.Context, id string) (*models.User, error) {
	var user models.User
	query := `SELECT id, COALESCE(email, ''), name, avatar_url, is_placeholder, claimed_by, claimed_at, created_at, updated_at 
	          FROM users WHERE id = $1`

	err := r.getQuerier().QueryRow(ctx, query, id).Scan(
		&user.ID, &user.Email, &user.Name, &user.AvatarURL, &user.IsPlaceholder,
		&user.ClaimedBy, &user.ClaimedAt, &user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("getting user by id: %w", err)
	}
	return &user, nil
}

// GetKnown finds someone by ID who is a friend of this person or in one of their groups.
func (r *userRepository) GetKnown(ctx context.Context, userID, id string) (*models.User, error) {
	var user models.User
	err := r.getQuerier().QueryRow(ctx, `
		SELECT id, name FROM users u WHERE id = $2 AND NOT is_placeholder AND email IS NOT NULL AND (
			EXISTS (SELECT 1 FROM friends WHERE user_id = $1 AND friend_id = u.id)
			OR EXISTS (SELECT 1 FROM group_members a JOIN group_members b ON b.group_id = a.group_id WHERE a.user_id = $1 AND b.user_id = u.id)
		)`, userID, id).Scan(&user.ID, &user.Name)
	if err != nil {
		return nil, fmt.Errorf("getting known user: %w", err)
	}
	return &user, nil
}

func (r *userRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	var user models.User
	query := `SELECT id, COALESCE(email, ''), name, avatar_url, is_placeholder, claimed_by, claimed_at, created_at, updated_at 
	          FROM users WHERE LOWER(email) = LOWER($1) ORDER BY email = $1 DESC LIMIT 1`

	err := r.getQuerier().QueryRow(ctx, query, email).Scan(
		&user.ID, &user.Email, &user.Name, &user.AvatarURL, &user.IsPlaceholder,
		&user.ClaimedBy, &user.ClaimedAt, &user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("getting user by email: %w", err)
	}
	return &user, nil
}

func (r *userRepository) Create(ctx context.Context, user *models.User) error {
	query := `INSERT INTO users (id, email, name, avatar_url, is_placeholder, created_at, updated_at)
	          VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
	          ON CONFLICT (id) DO UPDATE SET
	              email = EXCLUDED.email,
	              name = EXCLUDED.name,
	              avatar_url = EXCLUDED.avatar_url,
	              updated_at = NOW()`

	var email interface{} = user.Email
	if user.Email == "" {
		email = nil
	}

	_, err := r.getQuerier().Exec(ctx, query, user.ID, email, user.Name, user.AvatarURL, user.IsPlaceholder)
	if err != nil {
		return fmt.Errorf("creating user: %w", err)
	}
	return nil
}

func (r *userRepository) Update(ctx context.Context, user *models.User) error {
	query := `UPDATE users SET name = $1, avatar_url = $2, updated_at = NOW()
	          WHERE id = $3`

	_, err := r.getQuerier().Exec(ctx, query, user.Name, user.AvatarURL, user.ID)
	if err != nil {
		return fmt.Errorf("updating user: %w", err)
	}
	return nil
}

func (r *userRepository) UpdateAvatarURL(ctx context.Context, userID string, avatarURL string) error {
	query := `UPDATE users SET avatar_url = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.getQuerier().Exec(ctx, query, avatarURL, userID)
	if err != nil {
		return fmt.Errorf("updating user avatar: %w", err)
	}
	return nil
}

// Anonymize removes who someone was but keeps their side of shared expenses. Deleting the row
// would take those with it and leave other people with money owed to nobody.
func (r *userRepository) Anonymize(ctx context.Context, id string) error {
	queries := []string{
		`UPDATE users SET name = 'Deleted user', email = NULL, avatar_url = NULL, friend_code = NULL, updated_at = NOW() WHERE id = $1`,
		`DELETE FROM comment_reactions WHERE user_id = $1`,
		`DELETE FROM comments WHERE user_id = $1`,
		`DELETE FROM friends WHERE user_id = $1 OR friend_id = $1`,
		// The clean-up removes the pictures.
		`DELETE FROM tickets WHERE user_id = $1`,
		`UPDATE groups SET couples = (SELECT COALESCE(jsonb_agg(p), '[]') FROM jsonb_array_elements(couples) p WHERE NOT p ? $1) WHERE couples::TEXT LIKE '%' || $1 || '%'`,
		// They stay in their groups, so that old bills keep adding up, but nothing new is on them.
		`UPDATE recurring_bills SET problem = 'Someone on this bill has deleted their account.' WHERE bill::TEXT LIKE '%' || $1 || '%'`,
	}
	for _, query := range queries {
		if _, err := r.getQuerier().Exec(ctx, query, id); err != nil {
			return fmt.Errorf("anonymizing user: %w", err)
		}
	}
	return nil
}

// Search finds people by exact email, or by name among people the user already shares a group
// with. Anything wider would let anyone browse everybody's email address.
func (r *userRepository) Search(ctx context.Context, userID, queryStr string) ([]models.User, error) {
	query := `
		SELECT id, COALESCE(email, ''), name, avatar_url, is_placeholder, claimed_by, claimed_at, created_at, updated_at
		FROM users
		WHERE is_placeholder = FALSE AND email IS NOT NULL AND id <> $2 AND (
			LOWER(email) = LOWER($1) OR (name ILIKE '%' || $1 || '%' AND EXISTS (
				SELECT 1 FROM group_members o JOIN group_members m ON m.group_id = o.group_id
				WHERE o.user_id = users.id AND m.user_id = $2
			))
		)
		LIMIT 10
	`
	rows, err := r.getQuerier().Query(ctx, query, queryStr, userID)
	if err != nil {
		return nil, fmt.Errorf("searching users: %w", err)
	}
	defer rows.Close()

	users := []models.User{}
	for rows.Next() {
		var u models.User
		if err := rows.Scan(
			&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.IsPlaceholder,
			&u.ClaimedBy, &u.ClaimedAt, &u.CreatedAt, &u.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return users, nil
}

func (r *userRepository) GetUnclaimedPlaceholders(ctx context.Context, userID string) ([]models.User, error) {
	query := `
		SELECT id, COALESCE(email, ''), name, avatar_url, is_placeholder, claimed_by, claimed_at, created_at, updated_at
		FROM users
		WHERE is_placeholder = TRUE AND claimed_by IS NULL AND EXISTS (
			SELECT 1 FROM group_members p JOIN group_members m ON m.group_id = p.group_id
			WHERE p.user_id = users.id AND m.user_id = $1
		)
		ORDER BY name
	`
	rows, err := r.getQuerier().Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("getting unclaimed placeholders: %w", err)
	}
	defer rows.Close()

	users := []models.User{}
	for rows.Next() {
		var u models.User
		if err := rows.Scan(
			&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.IsPlaceholder,
			&u.ClaimedBy, &u.ClaimedAt, &u.CreatedAt, &u.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning placeholder: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return users, nil
}

// ClaimPlaceholder gives a placeholder's expenses to a real member of the same group. The
// requester has to be in that group too. It reports false if that is not the case, or if the
// placeholder was already claimed. Must run in a transaction.
func (r *userRepository) ClaimPlaceholder(ctx context.Context, placeholderID, targetID, requesterID string) (bool, error) {
	// Bills and taps that are being saved right now have to land before the placeholder is moved,
	// or they would stay behind on someone who is no longer in the group.
	for _, query := range []string{
		`SELECT 1 FROM groups WHERE id IN (SELECT group_id FROM group_members WHERE user_id = $1) ORDER BY id FOR UPDATE`,
		`SELECT 1 FROM tabs WHERE closed_at IS NULL AND group_id IN (SELECT group_id FROM group_members WHERE user_id = $1) ORDER BY id FOR UPDATE`,
	} {
		if _, err := r.getQuerier().Exec(ctx, query, placeholderID); err != nil {
			return false, fmt.Errorf("locking placeholder's groups: %w", err)
		}
	}
	tag, err := r.getQuerier().Exec(ctx, `
		UPDATE users SET claimed_by = $2::varchar, claimed_at = NOW(), updated_at = NOW()
		WHERE id = $1::varchar AND is_placeholder AND claimed_by IS NULL AND EXISTS (
			SELECT 1 FROM group_members p
			JOIN group_members t ON t.group_id = p.group_id AND t.user_id = $2::varchar
			JOIN group_members r ON r.group_id = p.group_id AND r.user_id = $3::varchar
			WHERE p.user_id = $1::varchar
		)`, placeholderID, targetID, requesterID)
	if err != nil {
		return false, fmt.Errorf("claiming placeholder: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	// Where both were on the same expense, their rows are added together.
	queries := []string{
		`UPDATE expense_payers t SET amount_paid = t.amount_paid + p.amount_paid
		 FROM expense_payers p WHERE p.user_id = $1 AND t.user_id = $2 AND t.expense_id = p.expense_id`,
		`DELETE FROM expense_payers p USING expense_payers t WHERE p.user_id = $1 AND t.user_id = $2 AND t.expense_id = p.expense_id`,
		`UPDATE expense_payers SET user_id = $2 WHERE user_id = $1`,
		`UPDATE expense_splits t SET amount = t.amount + p.amount, percentage = t.percentage + p.percentage, shares = t.shares + p.shares
		 FROM expense_splits p WHERE p.user_id = $1 AND t.user_id = $2 AND t.expense_id = p.expense_id`,
		`DELETE FROM expense_splits p USING expense_splits t WHERE p.user_id = $1 AND t.user_id = $2 AND t.expense_id = p.expense_id`,
		`UPDATE expense_splits SET user_id = $2 WHERE user_id = $1`,
		`DELETE FROM receipt_item_assignments p USING receipt_item_assignments t
		 WHERE p.user_id = $1 AND t.user_id = $2 AND t.receipt_item_id = p.receipt_item_id`,
		`UPDATE receipt_item_assignments SET user_id = $2 WHERE user_id = $1`,
		`UPDATE expenses SET paid_by_user_id = $2 WHERE paid_by_user_id = $1`,
		`UPDATE suggestions SET paid_by = $2 WHERE paid_by = $1`,
		`UPDATE tab_taps SET user_id = $2 WHERE user_id = $1`,
		`UPDATE tickets SET people = ARRAY_REPLACE(people, $1::TEXT, $2::TEXT) WHERE $1::TEXT = ANY(people)`,
		`UPDATE groups SET default_split = REPLACE(default_split::TEXT, $1, $2)::JSONB WHERE default_split::TEXT LIKE '%' || $1 || '%'`,
		`UPDATE suggestions SET suggested_by = $2 WHERE suggested_by = $1`,
		// They can change the bill themselves now.
		`DELETE FROM item_claims WHERE user_id = $1 AND $2 <> ''`,
		// Someone who is in a couple already stays in that one.
		`UPDATE groups SET couples = (SELECT COALESCE(jsonb_agg(p), '[]') FROM jsonb_array_elements(couples) p WHERE NOT p ? $1)
		 WHERE couples::TEXT LIKE '%' || $1 || '%' AND EXISTS (SELECT 1 FROM jsonb_array_elements(couples) p WHERE p ? $2 AND NOT p ? $1)`,
		`UPDATE groups SET couples = REPLACE(couples::TEXT, $1, $2)::JSONB WHERE couples::TEXT LIKE '%' || $1 || '%'`,
		`UPDATE recurring_bills SET bill = REPLACE(bill::TEXT, $1, $2)::JSONB WHERE bill::TEXT LIKE '%' || $1 || '%'`,
		`UPDATE expense_history SET before = REPLACE(before::TEXT, $1, $2)::JSONB, after = REPLACE(after::TEXT, $1, $2)::JSONB
		 WHERE before::TEXT LIKE '%' || $1 || '%' OR after::TEXT LIKE '%' || $1 || '%'`,
	}
	for _, query := range queries {
		if _, err := r.getQuerier().Exec(ctx, query, placeholderID, targetID); err != nil {
			return false, fmt.Errorf("transferring placeholder expenses: %w", err)
		}
	}
	if _, err := r.getQuerier().Exec(ctx, `DELETE FROM group_members WHERE user_id = $1`, placeholderID); err != nil {
		return false, fmt.Errorf("removing claimed placeholder from group: %w", err)
	}
	return true, nil
}
