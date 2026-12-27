package repository

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"

	"unwise-backend/database"
	"unwise-backend/models"

	"github.com/jackc/pgx/v5"
)

type ExpenseRepository interface {
	GetByID(ctx context.Context, id string) (*models.Expense, error)
	GetByGroupID(ctx context.Context, groupID string) ([]models.Expense, error)
	GetTransactionsByGroupID(ctx context.Context, groupID string) ([]models.Transaction, error)
	GetRecentTransactionsForUser(ctx context.Context, userID string, limit int) ([]models.Expense, error)
	GetUserBalanceInGroup(ctx context.Context, groupID, userID string) (float64, error)
	GetUserTotalBalance(ctx context.Context, userID string) ([]models.CurrencyAmount, []models.CurrencyAmount, []models.CurrencyAmount, error)
	Create(ctx context.Context, expense *models.Expense) error
	IsIDTaken(ctx context.Context, id, groupID string) (bool, error)
	IsOpenSuggestion(ctx context.Context, id string) (bool, error)
	GetChosenCategory(ctx context.Context, id string) (string, error)
	ChooseCategory(ctx context.Context, id, category string) error
	CloseTab(ctx context.Context, id, groupID string) (version int, err error)
	Update(ctx context.Context, expense *models.Expense) (bool, error)
	GetExplanation(ctx context.Context, id, key string) (string, error)
	UpdateExplanation(ctx context.Context, id, explanation, key string) error
	Delete(ctx context.Context, id string) error
	GetSplits(ctx context.Context, expenseID string) ([]models.ExpenseSplit, error)
	CreateSplit(ctx context.Context, split *models.ExpenseSplit) error
	DeleteSplits(ctx context.Context, expenseID string) error
	GetPayers(ctx context.Context, expenseID string) ([]models.ExpensePayer, error)
	CreatePayer(ctx context.Context, payer *models.ExpensePayer) error
	DeletePayers(ctx context.Context, expenseID string) error
	GetReceiptItems(ctx context.Context, expenseID string) ([]models.ReceiptItem, error)
	GetReceiptItemsByGroup(ctx context.Context, groupID string) (map[string][]models.ReceiptItem, error)
	Search(ctx context.Context, userID, text string, limit int) ([]models.SearchResult, error)
	CreateReceiptItem(ctx context.Context, item *models.ReceiptItem) error
	GetReceiptItemAssignments(ctx context.Context, receiptItemID string) ([]models.ReceiptItemAssignment, error)
	CreateReceiptItemAssignment(ctx context.Context, assignment *models.ReceiptItemAssignment) error
	DeleteReceiptItems(ctx context.Context, expenseID string) error
	GetSplitsByExpenseIDs(ctx context.Context, expenseIDs []string) (map[string][]models.ExpenseSplit, error)
	GetPayersByExpenseIDs(ctx context.Context, expenseIDs []string) (map[string][]models.ExpensePayer, error)
	GetGroupBalancesByUserID(ctx context.Context, userID string, groupIDs []string) (map[string][]models.CurrencyAmount, error)
	GetGroupMemberBalances(ctx context.Context, groupID string) (map[string]map[string]float64, error)
	GetPairwiseBalances(ctx context.Context, userID, friendID string, groupIDs []string) (map[string]float64, error)
	GetPairwiseBalancesAllFriends(ctx context.Context, userID string) (map[string]map[string]float64, error)
	AddHistory(ctx context.Context, event models.ExpenseEvent) error
	GetHistory(ctx context.Context, expenseID string) ([]models.ExpenseEvent, error)
	GetGroupHistory(ctx context.Context, groupID string, limit int) ([]models.ExpenseEvent, error)
	GetNames(ctx context.Context, userIDs []string) (map[string]string, error)
	WithTx(tx database.Querier) ExpenseRepository
}

type expenseRepository struct {
	db *database.DB
	tx database.Querier
}

func NewExpenseRepository(db *database.DB) ExpenseRepository {
	return &expenseRepository{db: db}
}

func (r *expenseRepository) WithTx(tx database.Querier) ExpenseRepository {
	return &expenseRepository{db: r.db, tx: tx}
}

func (r *expenseRepository) getQuerier() database.Querier {
	if r.tx != nil {
		return r.tx
	}
	return r.db.Pool
}

func (r *expenseRepository) GetByID(ctx context.Context, id string) (*models.Expense, error) {
	var expense models.Expense
	query := `SELECT id, group_id, paid_by_user_id, total_amount, currency, description, 
	          receipt_image_url, type, category, tax, cgst, sgst, service_charge, adjustments, recurring_id, explanation, created_at, updated_at, 
	          transaction_timestamp, date_only::TEXT, time_only::TEXT
	          FROM expenses WHERE id = $1`

	err := r.getQuerier().QueryRow(ctx, query, id).Scan(
		&expense.ID, &expense.GroupID, &expense.PaidByUserID, &expense.TotalAmount, &expense.Currency,
		&expense.Description, &expense.ReceiptImageURL, &expense.Type, &expense.Category,
		&expense.Tax, &expense.CGST, &expense.SGST, &expense.ServiceCharge, &expense.Adjustments, &expense.RecurringID, &expense.Explanation,
		&expense.CreatedAt, &expense.UpdatedAt, &expense.DateISO, &expense.Date, &expense.Time,
	)
	if err != nil {
		return nil, fmt.Errorf("getting expense by id: %w", err)
	}

	payers, err := r.GetPayers(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting expense payers: %w", err)
	}
	expense.Payers = payers

	splits, err := r.GetSplits(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting expense splits: %w", err)
	}
	expense.Splits = splits
	receiptItems, err := r.GetReceiptItems(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting receipt items: %w", err)
	}
	expense.ReceiptItems = receiptItems

	return &expense, nil
}

func (r *expenseRepository) GetByGroupID(ctx context.Context, groupID string) ([]models.Expense, error) {
	query := `SELECT id, group_id, paid_by_user_id, total_amount, currency, description,
	          receipt_image_url, type, category, tax, cgst, sgst, service_charge, explanation, created_at, updated_at, 
	          transaction_timestamp, date_only::TEXT, time_only::TEXT
	          FROM expenses WHERE group_id = $1
	          ORDER BY transaction_timestamp DESC, created_at DESC`

	rows, err := r.getQuerier().Query(ctx, query, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting expenses by group id: %w", err)
	}
	defer rows.Close()

	var expenses []models.Expense
	expenseIDs := make([]string, 0)
	for rows.Next() {
		var expense models.Expense
		if err := rows.Scan(
			&expense.ID, &expense.GroupID, &expense.PaidByUserID, &expense.TotalAmount, &expense.Currency,
			&expense.Description, &expense.ReceiptImageURL, &expense.Type, &expense.Category,
			&expense.Tax, &expense.CGST, &expense.SGST, &expense.ServiceCharge, &expense.Explanation,
			&expense.CreatedAt, &expense.UpdatedAt, &expense.DateISO, &expense.Date, &expense.Time,
		); err != nil {
			return nil, fmt.Errorf("scanning expense: %w", err)
		}
		expenses = append(expenses, expense)
		expenseIDs = append(expenseIDs, expense.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	if len(expenseIDs) > 0 {
		allSplits, err := r.GetSplitsByExpenseIDs(ctx, expenseIDs)
		if err != nil {
			return nil, fmt.Errorf("batch getting splits: %w", err)
		}

		allPayers, err := r.GetPayersByExpenseIDs(ctx, expenseIDs)
		if err != nil {
			return nil, fmt.Errorf("batch getting payers: %w", err)
		}

		allReceiptItems := make(map[string][]models.ReceiptItem)
		for _, expenseID := range expenseIDs {
			items, err := r.GetReceiptItems(ctx, expenseID)
			if err != nil {
				return nil, fmt.Errorf("getting receipt items for expense %s: %w", expenseID, err)
			}
			allReceiptItems[expenseID] = items
		}

		for i := range expenses {
			if splits := allSplits[expenses[i].ID]; splits != nil {
				expenses[i].Splits = splits
			} else {
				expenses[i].Splits = []models.ExpenseSplit{}
			}

			if payers := allPayers[expenses[i].ID]; payers != nil {
				expenses[i].Payers = payers
			} else {
				expenses[i].Payers = []models.ExpensePayer{}
			}

			if items := allReceiptItems[expenses[i].ID]; items != nil {
				expenses[i].ReceiptItems = items
			} else {
				expenses[i].ReceiptItems = []models.ReceiptItem{}
			}
		}
	}

	return expenses, nil
}

// IsIDTaken reports whether another group has a tab, a suggestion or a deleted expense with this
// ID. Its own expense will need it, and its history can be found by it.
func (r *expenseRepository) IsIDTaken(ctx context.Context, id, groupID string) (isTaken bool, err error) {
	err = r.getQuerier().QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM tabs WHERE id = $1 AND group_id <> $2)
		    OR EXISTS (SELECT 1 FROM suggestions WHERE id = $1 AND group_id <> $2)
		    OR EXISTS (SELECT 1 FROM expense_history WHERE expense_id = $1 AND group_id <> $2)`, id, groupID).Scan(&isTaken)
	if err != nil {
		return false, fmt.Errorf("checking expense ID: %w", err)
	}
	return isTaken, nil
}

// GetChosenCategory returns "" when nobody chose one.
func (r *expenseRepository) GetChosenCategory(ctx context.Context, id string) (category string, err error) {
	if err = r.getQuerier().QueryRow(ctx, `SELECT COALESCE(MAX(spent_on), '') FROM expenses WHERE id = $1 AND spent_on_chosen_at IS NOT NULL`, id).Scan(&category); err != nil {
		return "", fmt.Errorf("getting chosen category: %w", err)
	}
	return category, nil
}

// ChooseCategory leaves updated_at alone, so that it does not get in the way of someone editing the bill.
func (r *expenseRepository) ChooseCategory(ctx context.Context, id, category string) error {
	if _, err := r.getQuerier().Exec(ctx, `UPDATE expenses SET spent_on = $2, spent_on_chosen_at = NOW() WHERE id = $1`, id, category); err != nil {
		return fmt.Errorf("choosing category: %w", err)
	}
	return nil
}

// IsOpenSuggestion reports whether someone is still being asked about this bill.
func (r *expenseRepository) IsOpenSuggestion(ctx context.Context, id string) (isOpen bool, err error) {
	if err = r.getQuerier().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM suggestions WHERE id = $1)`, id).Scan(&isOpen); err != nil {
		return false, fmt.Errorf("checking suggestion: %w", err)
	}
	return isOpen, nil
}

// CloseTab closes the tab that an expense is made from, if it is one, and returns its version. Locking it first keeps out taps that arrive at the same moment.
func (r *expenseRepository) CloseTab(ctx context.Context, id, groupID string) (version int, err error) {
	if _, err := r.getQuerier().Exec(ctx, `SELECT 1 FROM tabs WHERE id = $1 AND group_id = $2 FOR UPDATE`, id, groupID); err != nil {
		return 0, fmt.Errorf("locking tab: %w", err)
	}
	if _, err := r.getQuerier().Exec(ctx, `UPDATE tabs SET closed_at = NOW() WHERE id = $1 AND group_id = $2 AND closed_at IS NULL`, id, groupID); err != nil {
		return 0, fmt.Errorf("closing tab: %w", err)
	}
	if err := r.getQuerier().QueryRow(ctx, tabVersion, id).Scan(&version); err != nil {
		return 0, fmt.Errorf("getting tab version: %w", err)
	}
	return version, nil
}

func (r *expenseRepository) Create(ctx context.Context, expense *models.Expense) error {
	category := expense.Category
	if category == "" {
		category = models.TransactionCategoryExpense
	}

	query := `INSERT INTO expenses (id, group_id, paid_by_user_id, total_amount, currency, description,
	          receipt_image_url, type, category, tax, cgst, sgst, service_charge, created_at, updated_at, transaction_timestamp, date_only, time_only, adjustments, recurring_id)
	          VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW(), NOW(), $14, $15, $16, $17, $18)`

	_, err := r.getQuerier().Exec(ctx, query,
		expense.ID, expense.GroupID, expense.PaidByUserID, expense.TotalAmount, expense.Currency,
		expense.Description, expense.ReceiptImageURL, expense.Type, category,
		expense.Tax, expense.CGST, expense.SGST, expense.ServiceCharge, expense.DateISO, expense.Date, expense.Time, expense.Adjustments, expense.RecurringID,
	)
	if err != nil {
		return fmt.Errorf("creating expense: %w", err)
	}
	return nil
}

// Update reports false when the expense changed after expense.UpdatedAt.
func (r *expenseRepository) Update(ctx context.Context, expense *models.Expense) (bool, error) {
	query := `UPDATE expenses SET total_amount = $1, description = $2, 
	          receipt_image_url = $3, type = $4, category = $5, 
	          tax = $6, cgst = $7, sgst = $8, service_charge = $9, transaction_timestamp = $10, date_only = $11, time_only = $12, currency = $13,
	          paid_by_user_id = $14, adjustments = $17, updated_at = NOW(),
	          spent_on = CASE WHEN spent_on_chosen_at IS NOT NULL OR description = $2 THEN spent_on END
	          WHERE id = $15 AND updated_at = $16`

	tag, err := r.getQuerier().Exec(ctx, query,
		expense.TotalAmount, expense.Description, expense.ReceiptImageURL,
		expense.Type, expense.Category,
		expense.Tax, expense.CGST, expense.SGST, expense.ServiceCharge, expense.DateISO, expense.Date, expense.Time,
		expense.Currency, expense.PaidByUserID, expense.ID, expense.UpdatedAt, expense.Adjustments,
	)
	if err != nil {
		return false, fmt.Errorf("updating expense: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// GetExplanation returns the saved explanation, or "" if it was based on something else.
func (r *expenseRepository) GetExplanation(ctx context.Context, id, key string) (string, error) {
	var explanation string
	query := `SELECT COALESCE(MAX(explanation), '') FROM expenses WHERE id = $1 AND explanation_key = $2`
	if err := r.getQuerier().QueryRow(ctx, query, id, key).Scan(&explanation); err != nil {
		return "", fmt.Errorf("getting explanation: %w", err)
	}
	return explanation, nil
}

func (r *expenseRepository) UpdateExplanation(ctx context.Context, id, explanation, key string) error {
	query := `UPDATE expenses SET explanation = $1, explanation_key = $2 WHERE id = $3`
	_, err := r.getQuerier().Exec(ctx, query, explanation, key, id)
	if err != nil {
		return fmt.Errorf("updating expense explanation: %w", err)
	}
	return nil
}

func (r *expenseRepository) Delete(ctx context.Context, id string) error {
	query := `DELETE FROM expenses WHERE id = $1`

	_, err := r.getQuerier().Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("deleting expense: %w", err)
	}
	return nil
}

func (r *expenseRepository) GetSplits(ctx context.Context, expenseID string) ([]models.ExpenseSplit, error) {
	query := `SELECT id, expense_id, user_id, amount, percentage, shares, created_at, updated_at
	          FROM expense_splits WHERE expense_id = $1`

	rows, err := r.getQuerier().Query(ctx, query, expenseID)
	if err != nil {
		return nil, fmt.Errorf("getting expense splits: %w", err)
	}
	defer rows.Close()

	var splits []models.ExpenseSplit
	for rows.Next() {
		var split models.ExpenseSplit
		if err := rows.Scan(
			&split.ID, &split.ExpenseID, &split.UserID, &split.Amount,
			&split.Percentage, &split.Shares, &split.CreatedAt, &split.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning expense split: %w", err)
		}
		splits = append(splits, split)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return splits, nil
}

func (r *expenseRepository) CreateSplit(ctx context.Context, split *models.ExpenseSplit) error {
	query := `INSERT INTO expense_splits (id, expense_id, user_id, amount, percentage, shares, created_at, updated_at)
	          VALUES ($1, $2, $3, $4, $5, $6, NOW(), NOW())`

	_, err := r.getQuerier().Exec(ctx, query,
		split.ID, split.ExpenseID, split.UserID, split.Amount, split.Percentage, split.Shares,
	)
	if err != nil {
		return fmt.Errorf("creating expense split: %w", err)
	}
	return nil
}

func (r *expenseRepository) DeleteSplits(ctx context.Context, expenseID string) error {
	query := `DELETE FROM expense_splits WHERE expense_id = $1`

	_, err := r.getQuerier().Exec(ctx, query, expenseID)
	if err != nil {
		return fmt.Errorf("deleting expense splits: %w", err)
	}
	return nil
}

// GetReceiptItemsByGroup returns the items of all bills in a group by the ID of the bill, with only
// what a phone needs to change a bill without a connection.
func (r *expenseRepository) GetReceiptItemsByGroup(ctx context.Context, groupID string) (map[string][]models.ReceiptItem, error) {
	rows, err := r.getQuerier().Query(ctx, `
		SELECT i.expense_id, i.id, i.name, i.price::FLOAT8, ARRAY(SELECT a.user_id FROM receipt_item_assignments a WHERE a.receipt_item_id = i.id ORDER BY a.user_id)::TEXT[]
		FROM receipt_items i JOIN expenses e ON e.id = i.expense_id
		WHERE e.group_id = $1 ORDER BY i.expense_id, i.position, i.ctid`, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting receipt items of group: %w", err)
	}
	items := map[string][]models.ReceiptItem{}
	var item models.ReceiptItem
	var people []string
	if _, err := pgx.ForEachRow(rows, []any{&item.ExpenseID, &item.ID, &item.Name, &item.Price, &people}, func() error {
		next := item
		next.Assignments = []models.ReceiptItemAssignment{}
		for _, person := range people {
			next.Assignments = append(next.Assignments, models.ReceiptItemAssignment{ReceiptItemID: item.ID, UserID: person})
		}
		items[item.ExpenseID] = append(items[item.ExpenseID], next)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading receipt items of group: %w", err)
	}
	return items, nil
}

func (r *expenseRepository) GetReceiptItems(ctx context.Context, expenseID string) ([]models.ReceiptItem, error) {
	query := `SELECT id, expense_id, name, price, created_at
	          FROM receipt_items WHERE expense_id = $1
	          -- Older items all have the same position and time, so their place in the table has to do.
	          ORDER BY position, ctid`

	rows, err := r.getQuerier().Query(ctx, query, expenseID)
	if err != nil {
		return nil, fmt.Errorf("getting receipt items: %w", err)
	}
	defer rows.Close()

	var items []models.ReceiptItem
	itemIDs := make([]string, 0)
	itemMap := make(map[string]*models.ReceiptItem)

	for rows.Next() {
		var item models.ReceiptItem
		if err := rows.Scan(
			&item.ID, &item.ExpenseID, &item.Name, &item.Price, &item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning receipt item: %w", err)
		}
		item.Assignments = []models.ReceiptItemAssignment{}
		items = append(items, item)
		itemIDs = append(itemIDs, item.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	if len(itemIDs) == 0 {
		return items, nil
	}

	for i := range items {
		itemMap[items[i].ID] = &items[i]
	}

	assignQuery := `SELECT id, receipt_item_id, user_id, created_at
	               FROM receipt_item_assignments WHERE receipt_item_id = ANY($1)`

	aRows, err := r.getQuerier().Query(ctx, assignQuery, itemIDs)
	if err != nil {
		return nil, fmt.Errorf("getting batch receipt assignments: %w", err)
	}
	defer aRows.Close()

	for aRows.Next() {
		var a models.ReceiptItemAssignment
		if err := aRows.Scan(&a.ID, &a.ReceiptItemID, &a.UserID, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning assignment: %w", err)
		}
		if item, ok := itemMap[a.ReceiptItemID]; ok {
			item.Assignments = append(item.Assignments, a)
		}
	}
	if err := aRows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return items, nil
}

func (r *expenseRepository) CreateReceiptItem(ctx context.Context, item *models.ReceiptItem) error {
	query := `INSERT INTO receipt_items (id, expense_id, name, price, position, created_at)
	          VALUES ($1, $2, $3, $4, $5, NOW())`

	_, err := r.getQuerier().Exec(ctx, query, item.ID, item.ExpenseID, item.Name, item.Price, item.Position)
	if err != nil {
		return fmt.Errorf("creating receipt item: %w", err)
	}
	return nil
}

func (r *expenseRepository) GetReceiptItemAssignments(ctx context.Context, receiptItemID string) ([]models.ReceiptItemAssignment, error) {
	query := `SELECT id, receipt_item_id, user_id, created_at
	          FROM receipt_item_assignments WHERE receipt_item_id = $1`

	rows, err := r.getQuerier().Query(ctx, query, receiptItemID)
	if err != nil {
		return nil, fmt.Errorf("getting receipt item assignments: %w", err)
	}
	defer rows.Close()

	var assignments []models.ReceiptItemAssignment
	for rows.Next() {
		var assignment models.ReceiptItemAssignment
		if err := rows.Scan(
			&assignment.ID, &assignment.ReceiptItemID, &assignment.UserID, &assignment.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning receipt item assignment: %w", err)
		}
		assignments = append(assignments, assignment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return assignments, nil
}

func (r *expenseRepository) CreateReceiptItemAssignment(ctx context.Context, assignment *models.ReceiptItemAssignment) error {
	query := `INSERT INTO receipt_item_assignments (id, receipt_item_id, user_id, created_at)
	          VALUES ($1, $2, $3, NOW())`

	_, err := r.getQuerier().Exec(ctx, query, assignment.ID, assignment.ReceiptItemID, assignment.UserID)
	if err != nil {
		return fmt.Errorf("creating receipt item assignment: %w", err)
	}
	return nil
}

func (r *expenseRepository) GetTransactionsByGroupID(ctx context.Context, groupID string) ([]models.Transaction, error) {
	query := `SELECT e.id, e.group_id, e.paid_by_user_id, e.total_amount, e.currency, e.description,
	          e.receipt_image_url, e.type, e.category, e.tax, e.cgst, e.sgst, e.service_charge, e.adjustments, e.recurring_id, e.explanation,
	          e.created_at, e.updated_at, e.transaction_timestamp, e.date_only::TEXT, e.time_only::TEXT,
	          u.id, u.email, u.name, u.avatar_url, u.created_at, u.updated_at
	          FROM expenses e
	          LEFT JOIN users u ON e.paid_by_user_id = u.id
	          WHERE e.group_id = $1
	          ORDER BY e.transaction_timestamp DESC, e.created_at DESC`

	rows, err := r.getQuerier().Query(ctx, query, groupID)
	if err != nil {
		return nil, fmt.Errorf("getting transactions by group id: %w", err)
	}
	defer rows.Close()

	var transactions []models.Transaction
	transactionIDs := make([]string, 0)

	for rows.Next() {
		var t models.Transaction
		var userID, userEmail, userName sql.NullString
		var userAvatarURL sql.NullString
		var userCreatedAt, userUpdatedAt sql.NullTime

		err := rows.Scan(
			&t.ID, &t.GroupID, &t.PaidByUserID, &t.TotalAmount, &t.Currency,
			&t.Expense.Description, &t.ReceiptImageURL, &t.Expense.Type, &t.Category,
			&t.Tax, &t.CGST, &t.SGST, &t.ServiceCharge, &t.Adjustments, &t.RecurringID, &t.Explanation,
			&t.CreatedAt, &t.UpdatedAt, &t.DateISO, &t.Date, &t.Time,
			&userID, &userEmail, &userName, &userAvatarURL,
			&userCreatedAt, &userUpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning transaction: %w", err)
		}

		t.Type = string(t.Category)

		if userID.Valid {
			var avatarURL *string
			if userAvatarURL.Valid {
				avatarURL = &userAvatarURL.String
			}
			t.PaidByUser = &models.User{
				ID:        userID.String,
				Email:     userEmail.String,
				Name:      userName.String,
				AvatarURL: avatarURL,
				CreatedAt: userCreatedAt.Time,
				UpdatedAt: userUpdatedAt.Time,
			}
		}

		transactions = append(transactions, t)
		transactionIDs = append(transactionIDs, t.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	if len(transactionIDs) == 0 {
		return []models.Transaction{}, nil
	}

	allSplits, err := r.GetSplitsByExpenseIDs(ctx, transactionIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting splits: %w", err)
	}

	allPayers, err := r.GetPayersByExpenseIDs(ctx, transactionIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting payers: %w", err)
	}

	for i := range transactions {
		splits := allSplits[transactions[i].ID]
		if splits == nil {
			splits = []models.ExpenseSplit{}
		}
		transactions[i].Splits = splits

		payers := allPayers[transactions[i].ID]
		if payers == nil {
			payers = []models.ExpensePayer{}
		}
		transactions[i].Payers = payers
	}

	return transactions, nil
}

func (r *expenseRepository) GetPayers(ctx context.Context, expenseID string) ([]models.ExpensePayer, error) {
	query := `SELECT id, expense_id, user_id, amount_paid, created_at
	          FROM expense_payers WHERE expense_id = $1`

	rows, err := r.getQuerier().Query(ctx, query, expenseID)
	if err != nil {
		return nil, fmt.Errorf("getting expense payers: %w", err)
	}
	defer rows.Close()

	var payers []models.ExpensePayer
	for rows.Next() {
		var payer models.ExpensePayer
		if err := rows.Scan(
			&payer.ID, &payer.ExpenseID, &payer.UserID, &payer.AmountPaid, &payer.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning expense payer: %w", err)
		}
		payers = append(payers, payer)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return payers, nil
}

func (r *expenseRepository) CreatePayer(ctx context.Context, payer *models.ExpensePayer) error {
	query := `INSERT INTO expense_payers (id, expense_id, user_id, amount_paid, created_at)
	          VALUES ($1, $2, $3, $4, NOW())
	          ON CONFLICT (expense_id, user_id) DO UPDATE SET amount_paid = $4`

	_, err := r.getQuerier().Exec(ctx, query, payer.ID, payer.ExpenseID, payer.UserID, payer.AmountPaid)
	if err != nil {
		return fmt.Errorf("creating expense payer: %w", err)
	}
	return nil
}

func (r *expenseRepository) DeletePayers(ctx context.Context, expenseID string) error {
	query := `DELETE FROM expense_payers WHERE expense_id = $1`

	_, err := r.getQuerier().Exec(ctx, query, expenseID)
	if err != nil {
		return fmt.Errorf("deleting expense payers: %w", err)
	}
	return nil
}

func (r *expenseRepository) GetRecentTransactionsForUser(ctx context.Context, userID string, limit int) ([]models.Expense, error) {
	query := `SELECT DISTINCT e.id, e.group_id, e.paid_by_user_id, e.total_amount, e.currency, e.description,
	          e.receipt_image_url, e.type, e.category, e.tax, e.cgst, e.sgst, e.service_charge, e.explanation,
	          e.created_at, e.updated_at, e.transaction_timestamp, e.date_only::TEXT, e.time_only::TEXT
	          FROM expenses e
	          INNER JOIN group_members gm ON e.group_id = gm.group_id
	          WHERE gm.user_id = $1
	          ORDER BY e.transaction_timestamp DESC, e.created_at DESC
	          LIMIT $2`

	rows, err := r.getQuerier().Query(ctx, query, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("getting recent transactions: %w", err)
	}
	defer rows.Close()

	var expenses []models.Expense
	for rows.Next() {
		var expense models.Expense
		if err := rows.Scan(
			&expense.ID, &expense.GroupID, &expense.PaidByUserID, &expense.TotalAmount, &expense.Currency,
			&expense.Description, &expense.ReceiptImageURL, &expense.Type, &expense.Category,
			&expense.Tax, &expense.CGST, &expense.SGST, &expense.ServiceCharge, &expense.Explanation,
			&expense.CreatedAt, &expense.UpdatedAt, &expense.DateISO, &expense.Date, &expense.Time,
		); err != nil {
			return nil, fmt.Errorf("scanning expense: %w", err)
		}
		expenses = append(expenses, expense)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	return expenses, nil
}

// Search looks at names, receipt items, payers and amounts in every group the user is in.
func (r *expenseRepository) Search(ctx context.Context, userID, text string, limit int) ([]models.SearchResult, error) {
	pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text) + "%"
	rows, err := r.getQuerier().Query(ctx, `
		SELECT e.id, e.group_id, g.name, e.description, e.total_amount, e.currency, e.date_only::TEXT,
		       COALESCE((SELECT string_agg(u.name, ' and ' ORDER BY u.name) FROM expense_payers p JOIN users u ON u.id = p.user_id WHERE p.expense_id = e.id), ''),
		       CASE WHEN e.description ILIKE $2 THEN '' ELSE COALESCE((SELECT i.name FROM receipt_items i WHERE i.expense_id = e.id AND i.name ILIKE $2 ORDER BY i.name LIMIT 1), '') END
		FROM expenses e
		JOIN group_members m ON m.group_id = e.group_id AND m.user_id = $1
		JOIN groups g ON g.id = e.group_id
		WHERE e.description ILIKE $2
		   OR e.total_amount::TEXT LIKE REPLACE($2, ',', '')
		   OR EXISTS (SELECT 1 FROM receipt_items i WHERE i.expense_id = e.id AND i.name ILIKE $2)
		   OR EXISTS (SELECT 1 FROM expense_payers p JOIN users u ON u.id = p.user_id WHERE p.expense_id = e.id AND u.name ILIKE $2)
		ORDER BY (e.description ILIKE $2) DESC, e.transaction_timestamp DESC
		LIMIT $3`, userID, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("searching expenses: %w", err)
	}
	results, err := pgx.CollectRows(rows, pgx.RowToStructByPos[models.SearchResult])
	if err != nil {
		return nil, fmt.Errorf("reading search results: %w", err)
	}
	return results, nil
}

func (r *expenseRepository) GetUserBalanceInGroup(ctx context.Context, groupID, userID string) (float64, error) {
	query := `SELECT 
	          COALESCE(SUM(p.amount_paid), 0) - COALESCE(SUM(s.amount), 0) as balance
	          FROM expenses e
	          LEFT JOIN expense_payers p ON e.id = p.expense_id AND p.user_id = $2
	          LEFT JOIN expense_splits s ON e.id = s.expense_id AND s.user_id = $2
	          WHERE e.group_id = $1`

	var balance float64
	err := r.getQuerier().QueryRow(ctx, query, groupID, userID).Scan(&balance)
	if err != nil {
		return 0, fmt.Errorf("getting user balance in group: %w", err)
	}
	return balance, nil
}

func (r *expenseRepository) GetUserTotalBalance(ctx context.Context, userID string) ([]models.CurrencyAmount, []models.CurrencyAmount, []models.CurrencyAmount, error) {
	query := `
		WITH group_currency_nets AS (
			SELECT 
				e.group_id,
				e.currency,
				COALESCE(SUM(p.amount_paid), 0) - COALESCE(SUM(s.amount), 0) as balance
			FROM expenses e
			INNER JOIN group_members gm ON e.group_id = gm.group_id
			LEFT JOIN expense_payers p ON e.id = p.expense_id AND p.user_id = $1
			LEFT JOIN expense_splits s ON e.id = s.expense_id AND s.user_id = $1
			WHERE gm.user_id = $1
			GROUP BY e.group_id, e.currency
		)
		SELECT 
			currency,
			COALESCE(SUM(balance), 0) as total_net,
			COALESCE(SUM(CASE WHEN balance <= -0.005 THEN ABS(balance) ELSE 0 END), 0) as total_owe,
			COALESCE(SUM(CASE WHEN balance >= 0.005 THEN balance ELSE 0 END), 0) as total_owed
		FROM group_currency_nets
		GROUP BY currency
	`

	rows, err := r.getQuerier().Query(ctx, query, userID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("getting user total balance: %w", err)
	}
	defer rows.Close()

	var totalBalances, oweBalances, owedBalances []models.CurrencyAmount
	for rows.Next() {
		var currency string
		var totalNet, totalOwe, totalOwed float64
		if err := rows.Scan(&currency, &totalNet, &totalOwe, &totalOwed); err != nil {
			return nil, nil, nil, fmt.Errorf("scanning balance row: %w", err)
		}
		if math.Abs(totalNet) >= 0.005 {
			totalBalances = append(totalBalances, models.CurrencyAmount{Currency: currency, Amount: totalNet})
		}
		if totalOwe >= 0.005 {
			oweBalances = append(oweBalances, models.CurrencyAmount{Currency: currency, Amount: totalOwe})
		}
		if totalOwed >= 0.005 {
			owedBalances = append(owedBalances, models.CurrencyAmount{Currency: currency, Amount: totalOwed})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, fmt.Errorf("reading rows: %w", err)
	}

	return totalBalances, oweBalances, owedBalances, nil
}

func (r *expenseRepository) DeleteReceiptItems(ctx context.Context, expenseID string) error {
	query := `DELETE FROM receipt_items WHERE expense_id = $1`

	_, err := r.getQuerier().Exec(ctx, query, expenseID)
	if err != nil {
		return fmt.Errorf("deleting receipt items: %w", err)
	}
	return nil
}

func (r *expenseRepository) GetSplitsByExpenseIDs(ctx context.Context, expenseIDs []string) (map[string][]models.ExpenseSplit, error) {
	if len(expenseIDs) == 0 {
		return make(map[string][]models.ExpenseSplit), nil
	}

	query := `SELECT id, expense_id, user_id, amount, percentage, shares, created_at, updated_at
	          FROM expense_splits WHERE expense_id = ANY($1)`

	rows, err := r.getQuerier().Query(ctx, query, expenseIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting splits: %w", err)
	}
	defer rows.Close()

	result := make(map[string][]models.ExpenseSplit)
	for rows.Next() {
		var split models.ExpenseSplit
		if err := rows.Scan(&split.ID, &split.ExpenseID, &split.UserID, &split.Amount, &split.Percentage, &split.Shares, &split.CreatedAt, &split.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scanning split: %w", err)
		}
		result[split.ExpenseID] = append(result[split.ExpenseID], split)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return result, nil
}

func (r *expenseRepository) GetPayersByExpenseIDs(ctx context.Context, expenseIDs []string) (map[string][]models.ExpensePayer, error) {
	if len(expenseIDs) == 0 {
		return make(map[string][]models.ExpensePayer), nil
	}

	query := `SELECT id, expense_id, user_id, amount_paid, created_at
	          FROM expense_payers WHERE expense_id = ANY($1)`

	rows, err := r.getQuerier().Query(ctx, query, expenseIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting payers: %w", err)
	}
	defer rows.Close()

	result := make(map[string][]models.ExpensePayer)
	for rows.Next() {
		var payer models.ExpensePayer
		if err := rows.Scan(&payer.ID, &payer.ExpenseID, &payer.UserID, &payer.AmountPaid, &payer.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning payer: %w", err)
		}
		result[payer.ExpenseID] = append(result[payer.ExpenseID], payer)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return result, nil
}

func (r *expenseRepository) GetGroupBalancesByUserID(ctx context.Context, userID string, groupIDs []string) (map[string][]models.CurrencyAmount, error) {
	if len(groupIDs) == 0 {
		return make(map[string][]models.CurrencyAmount), nil
	}

	query := `
		WITH user_payments AS (
			SELECT e.group_id, e.currency, COALESCE(SUM(p.amount_paid), 0) as paid
			FROM expenses e
			JOIN expense_payers p ON e.id = p.expense_id
			WHERE e.group_id = ANY($2) AND p.user_id = $1
			GROUP BY e.group_id, e.currency
		),
		user_splits AS (
			SELECT e.group_id, e.currency, COALESCE(SUM(s.amount), 0) as owed
			FROM expenses e
			JOIN expense_splits s ON e.id = s.expense_id
			WHERE e.group_id = ANY($2) AND s.user_id = $1
			GROUP BY e.group_id, e.currency
		)
		SELECT 
			COALESCE(up.group_id, us.group_id) as group_id,
			COALESCE(up.currency, us.currency) as currency,
			COALESCE(up.paid, 0) - COALESCE(us.owed, 0) as balance
		FROM user_payments up
		FULL OUTER JOIN user_splits us ON up.group_id = us.group_id AND up.currency = us.currency
		ORDER BY currency
	`

	rows, err := r.getQuerier().Query(ctx, query, userID, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting group balances: %w", err)
	}
	defer rows.Close()

	result := make(map[string][]models.CurrencyAmount)
	for rows.Next() {
		var groupID string
		var balance models.CurrencyAmount
		if err := rows.Scan(&groupID, &balance.Currency, &balance.Amount); err != nil {
			return nil, fmt.Errorf("scanning balance: %w", err)
		}
		if math.Abs(balance.Amount) >= 0.005 {
			result[groupID] = append(result[groupID], balance)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return result, nil
}

func (r *expenseRepository) GetGroupMemberBalances(ctx context.Context, groupID string) (map[string]map[string]float64, error) {
	query := `
		WITH member_payments AS (
			SELECT e.currency, p.user_id, COALESCE(SUM(p.amount_paid), 0) as paid
			FROM expense_payers p
			JOIN expenses e ON e.id = p.expense_id
			WHERE e.group_id = $1
			GROUP BY e.currency, p.user_id
		),
		member_splits AS (
			SELECT e.currency, s.user_id, COALESCE(SUM(s.amount), 0) as owed
			FROM expense_splits s
			JOIN expenses e ON e.id = s.expense_id
			WHERE e.group_id = $1
			GROUP BY e.currency, s.user_id
		)
		SELECT 
			COALESCE(mp.user_id, ms.user_id) as user_id,
			COALESCE(mp.currency, ms.currency) as currency,
			COALESCE(mp.paid, 0) - COALESCE(ms.owed, 0) as balance
		FROM member_payments mp
		FULL OUTER JOIN member_splits ms ON mp.user_id = ms.user_id AND mp.currency = ms.currency
	`

	rows, err := r.getQuerier().Query(ctx, query, groupID)
	if err != nil {
		return nil, fmt.Errorf("batch getting group member balances: %w", err)
	}
	defer rows.Close()

	result := make(map[string]map[string]float64)
	for rows.Next() {
		var userID, currency string
		var balance float64
		if err := rows.Scan(&userID, &currency, &balance); err != nil {
			return nil, fmt.Errorf("scanning member balance: %w", err)
		}
		if result[userID] == nil {
			result[userID] = make(map[string]float64)
		}
		result[userID][currency] = balance
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return result, nil
}
func (r *expenseRepository) GetPairwiseBalances(ctx context.Context, userID, friendID string, groupIDs []string) (map[string]float64, error) {
	if len(groupIDs) == 0 {
		return make(map[string]float64), nil
	}

	query := `
		WITH group_balances AS (
			SELECT 
				e.group_id,
				u.user_id,
				COALESCE(SUM(p.amount_paid), 0) - COALESCE(SUM(s.amount), 0) as net_balance
			FROM expenses e
			CROSS JOIN (SELECT $1::text as user_id UNION SELECT $2::text as user_id) u
			LEFT JOIN expense_payers p ON e.id = p.expense_id AND p.user_id = u.user_id
			LEFT JOIN expense_splits s ON e.id = s.expense_id AND s.user_id = u.user_id
			WHERE e.group_id = ANY($3)
			GROUP BY e.group_id, u.user_id
		)
		SELECT 
			b1.group_id,
			b1.net_balance,
			b2.net_balance
		FROM group_balances b1
		JOIN group_balances b2 ON b1.group_id = b2.group_id
		WHERE b1.user_id = $1 AND b2.user_id = $2
	`

	rows, err := r.getQuerier().Query(ctx, query, userID, friendID, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("getting pairwise balances: %w", err)
	}
	defer rows.Close()

	result := make(map[string]float64)
	for rows.Next() {
		var groupID string
		var userNet, friendNet float64
		if err := rows.Scan(&groupID, &userNet, &friendNet); err != nil {
			return nil, fmt.Errorf("scanning pairwise balance: %w", err)
		}

		if userNet >= 0.005 && friendNet <= -0.005 {
			result[groupID] = math.Min(userNet, math.Abs(friendNet))
		} else if userNet <= -0.005 && friendNet >= 0.005 {
			result[groupID] = -math.Min(math.Abs(userNet), friendNet)
		} else {
			result[groupID] = 0
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return result, nil
}

func (r *expenseRepository) GetPairwiseBalancesAllFriends(ctx context.Context, userID string) (map[string]map[string]float64, error) {
	groupQuery := `SELECT group_id FROM group_members WHERE user_id = $1`
	groupRows, err := r.getQuerier().Query(ctx, groupQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("getting user groups: %w", err)
	}
	defer groupRows.Close()

	var groupIDs []string
	for groupRows.Next() {
		var gid string
		if err := groupRows.Scan(&gid); err != nil {
			return nil, fmt.Errorf("scanning group id: %w", err)
		}
		groupIDs = append(groupIDs, gid)
	}
	if err := groupRows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	if len(groupIDs) == 0 {
		return make(map[string]map[string]float64), nil
	}

	friendQuery := `SELECT friend_id FROM friends WHERE user_id = $1`
	friendRows, err := r.getQuerier().Query(ctx, friendQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("getting friends: %w", err)
	}
	defer friendRows.Close()

	friendSet := make(map[string]bool)
	for friendRows.Next() {
		var fid string
		if err := friendRows.Scan(&fid); err != nil {
			return nil, fmt.Errorf("scanning friend id: %w", err)
		}
		friendSet[fid] = true
	}
	if err := friendRows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}

	allGroupBalances, err := r.GetGroupMemberBalancesBatch(ctx, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting group member balances: %w", err)
	}

	result := make(map[string]map[string]float64)

	for _, groupID := range groupIDs {
		memberBalances := allGroupBalances[groupID]
		if memberBalances == nil {
			continue
		}

		type personBalance struct {
			userID  string
			balance float64
		}

		var creditors []personBalance
		var debtors []personBalance

		for uid, balance := range memberBalances {
			if balance >= 0.005 {
				creditors = append(creditors, personBalance{uid, balance})
			} else if balance <= -0.005 {
				debtors = append(debtors, personBalance{uid, math.Abs(balance)})
			}
		}

		sort.Slice(creditors, func(i, j int) bool {
			return creditors[i].userID < creditors[j].userID
		})
		sort.Slice(debtors, func(i, j int) bool {
			return debtors[i].userID < debtors[j].userID
		})

		pairwiseDebts := make(map[string]map[string]float64)

		for len(creditors) > 0 && len(debtors) > 0 {
			c := creditors[0]
			d := debtors[0]

			amount := math.Min(c.balance, d.balance)

			if _, exists := pairwiseDebts[d.userID]; !exists {
				pairwiseDebts[d.userID] = make(map[string]float64)
			}
			pairwiseDebts[d.userID][c.userID] = amount

			creditors[0].balance -= amount
			debtors[0].balance -= amount

			if creditors[0].balance < 0.005 {
				creditors = creditors[1:]
			}
			if debtors[0].balance < 0.005 {
				debtors = debtors[1:]
			}
		}

		for friendID := range friendSet {
			var balanceWithFriend float64

			if debts, ok := pairwiseDebts[friendID]; ok {
				if amount, ok := debts[userID]; ok {
					balanceWithFriend += amount
				}
			}

			if debts, ok := pairwiseDebts[userID]; ok {
				if amount, ok := debts[friendID]; ok {
					balanceWithFriend -= amount
				}
			}

			if math.Abs(balanceWithFriend) >= 0.005 {
				if _, exists := result[friendID]; !exists {
					result[friendID] = make(map[string]float64)
				}
				result[friendID][groupID] = balanceWithFriend
			}
		}
	}

	return result, nil
}

func (r *expenseRepository) GetGroupMemberBalancesBatch(ctx context.Context, groupIDs []string) (map[string]map[string]float64, error) {
	if len(groupIDs) == 0 {
		return make(map[string]map[string]float64), nil
	}

	query := `
		WITH member_payments AS (
			SELECT e.group_id, p.user_id, COALESCE(SUM(p.amount_paid), 0) as paid
			FROM expense_payers p
			JOIN expenses e ON e.id = p.expense_id
			WHERE e.group_id = ANY($1)
			GROUP BY e.group_id, p.user_id
		),
		member_splits AS (
			SELECT e.group_id, s.user_id, COALESCE(SUM(s.amount), 0) as owed
			FROM expense_splits s
			JOIN expenses e ON e.id = s.expense_id
			WHERE e.group_id = ANY($1)
			GROUP BY e.group_id, s.user_id
		)
		SELECT 
			COALESCE(mp.group_id, ms.group_id) as group_id,
			COALESCE(mp.user_id, ms.user_id) as user_id,
			COALESCE(mp.paid, 0) - COALESCE(ms.owed, 0) as balance
		FROM member_payments mp
		FULL OUTER JOIN member_splits ms ON mp.group_id = ms.group_id AND mp.user_id = ms.user_id
	`

	rows, err := r.getQuerier().Query(ctx, query, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("batch getting group member balances: %w", err)
	}
	defer rows.Close()

	result := make(map[string]map[string]float64)
	for rows.Next() {
		var groupID, userID string
		var balance float64
		if err := rows.Scan(&groupID, &userID, &balance); err != nil {
			return nil, fmt.Errorf("scanning member balance: %w", err)
		}
		if _, exists := result[groupID]; !exists {
			result[groupID] = make(map[string]float64)
		}
		result[groupID][userID] = balance
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading rows: %w", err)
	}
	return result, nil
}
