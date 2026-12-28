package services

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type ExpenseService interface {
	Search(ctx context.Context, userID, text string, limit int) ([]models.SearchResult, error)
	GetByID(ctx context.Context, expenseID, userID string) (*models.Expense, error)
	GetByGroupID(ctx context.Context, groupID, userID string) ([]models.Expense, error)
	Create(ctx context.Context, userID string, expense *models.Expense, splits []models.ExpenseSplit) (*models.Expense, error)
	Update(ctx context.Context, expenseID, userID string, expense *models.Expense, splits []models.ExpenseSplit) (*models.Expense, error)
	Delete(ctx context.Context, expenseID, userID string) error
	Restore(ctx context.Context, expenseID, userID string) (*models.Expense, error)
	SetAside(ctx context.Context, expenseID, userID string, expense *models.Expense, splits []models.ExpenseSplit) error
	History(ctx context.Context, expenseID, userID string) (*models.ExpenseHistory, error)
	GroupHistory(ctx context.Context, groupID, userID string) (*models.ExpenseHistory, error)
}

type expenseService struct {
	expenseRepo repository.ExpenseRepository
	groupRepo   repository.GroupRepository
	db          *database.DB
}

func NewExpenseService(expenseRepo repository.ExpenseRepository, groupRepo repository.GroupRepository, db *database.DB) ExpenseService {
	return &expenseService{
		expenseRepo: expenseRepo,
		groupRepo:   groupRepo,
		db:          db,
	}
}

func (s *expenseService) GetByID(ctx context.Context, expenseID, userID string) (*models.Expense, error) {
	zap.L().Debug("Getting expense by ID", zap.String("expense_id", expenseID), zap.String("user_id", userID))
	expense, err := s.expenseRepo.GetByID(ctx, expenseID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			zap.L().Debug("Expense not found", zap.String("expense_id", expenseID))
			return nil, apperrors.ExpenseNotFound()
		}
		zap.L().Error("Failed to get expense", zap.String("expense_id", expenseID), zap.Error(err))
		return nil, apperrors.DatabaseError("getting expense", err)
	}

	if err := RequireGroupMembership(ctx, s.groupRepo, expense.GroupID, userID); err != nil {
		return nil, err
	}

	return expense, nil
}

func (s *expenseService) GetByGroupID(ctx context.Context, groupID, userID string) ([]models.Expense, error) {
	zap.L().Debug("Getting expenses by group ID", zap.String("group_id", groupID), zap.String("user_id", userID))
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}

	expenses, err := s.expenseRepo.GetByGroupID(ctx, groupID)
	if err != nil {
		zap.L().Error("Failed to get group expenses", zap.String("group_id", groupID), zap.Error(err))
		return nil, apperrors.DatabaseError("getting expenses", err)
	}

	if expenses == nil {
		expenses = []models.Expense{}
	}
	return expenses, nil
}

func (s *expenseService) Create(ctx context.Context, userID string, expense *models.Expense, splits []models.ExpenseSplit) (*models.Expense, error) {
	return s.create(ctx, userID, expense, splits, "added", nil)
}

// create accepts people who have left when they were on the expense before.
func (s *expenseService) create(ctx context.Context, userID string, expense *models.Expense, splits []models.ExpenseSplit, action string, before *models.Expense) (*models.Expense, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, expense.GroupID, userID); err != nil {
		return nil, err
	}

	// The form sends its own ID, so trying again after a lost connection finds the expense that
	// was already saved instead of adding it twice.
	if expense.ID == "" {
		expense.ID = uuid.New().String()
	} else if existing, err := s.expenseRepo.GetByID(ctx, expense.ID); err == nil {
		if existing.GroupID != expense.GroupID {
			return nil, apperrors.InvalidRequest("Invalid expense ID.")
		}
		return existing, nil
	} else if !apperrors.IsNotFoundError(err) {
		return nil, apperrors.DatabaseError("getting expense", err)
	} else if isTaken, err := s.expenseRepo.IsIDTaken(ctx, expense.ID, expense.GroupID); err != nil {
		return nil, apperrors.DatabaseError("checking expense ID", err)
	} else if isTaken {
		return nil, apperrors.InvalidRequest("Invalid expense ID.")
	} else if events, err := s.expenseRepo.GetHistory(ctx, expense.ID); err != nil {
		return nil, apperrors.DatabaseError("getting history", err)
	} else if len(events) > 0 && action == "added" {
		// A phone that never got the answer sends the bill again, maybe after someone deleted it.
		// Accepting a suggestion a second time is on purpose.
		if isOpen, err := s.expenseRepo.IsOpenSuggestion(ctx, expense.ID); err != nil {
			return nil, apperrors.DatabaseError("checking suggestion", err)
		} else if !isOpen {
			return nil, apperrors.ExpenseDeleted()
		}
	}

	if expense.DateISO.IsZero() {
		expense.DateISO = time.Now()
		expense.Date = expense.DateISO.Format("2006-01-02")
		expense.Time = expense.DateISO.Format("15:04")
	}

	if expense.Category == "" {
		expense.Category = models.TransactionCategoryExpense
	}

	if expense.Type == "" {
		expense.Type = models.ExpenseTypeEqual
	}

	currency, err := resolveCurrency(ctx, s.groupRepo, expense.GroupID, expense.Currency)
	if err != nil {
		return nil, err
	}
	expense.Currency = currency

	if len(expense.Payers) == 0 {
		if expense.PaidByUserID == nil {
			expense.PaidByUserID = &userID
		}
		expense.Payers = []models.ExpensePayer{
			{
				ID:         uuid.New().String(),
				ExpenseID:  expense.ID,
				UserID:     *expense.PaidByUserID,
				AmountPaid: expense.TotalAmount,
			},
		}
	}

	if err := s.validateExpenseAmounts(expense, splits); err != nil {
		return nil, err
	}
	if err := checkAdjustments(expense); err != nil {
		return nil, err
	}
	roundToCents(expense, splits)
	// Putting back an old bill changes nothing about it.
	if action == "added" {
		if err := checkWholeUnits(expense, splits, nil); err != nil {
			return nil, err
		}
	}

	err = s.db.WithTx(ctx, func(q database.Querier) error {
		return s.insert(ctx, q, userID, expense, splits, action, before)
	})

	if apperrors.IsDuplicateError(err) {
		// Someone else saved this tab or suggestion at the same moment.
		if existing, getErr := s.expenseRepo.GetByID(ctx, expense.ID); getErr == nil && existing.GroupID == expense.GroupID {
			return existing, nil
		}
	}
	if err != nil {
		zap.L().Error("Failed to create expense transactionally", zap.String("group_id", expense.GroupID), zap.Error(err))
		return nil, err
	}

	zap.L().Info("Expense created successfully", zap.String("expense_id", expense.ID), zap.String("group_id", expense.GroupID), zap.Float64("amount", expense.TotalAmount))
	return s.expenseRepo.GetByID(ctx, expense.ID)
}

// insert saves a new expense that has been checked. Must run in a transaction.
func (s *expenseService) insert(ctx context.Context, q database.Querier, userID string, expense *models.Expense, splits []models.ExpenseSplit, action string, before *models.Expense) error {
	txRepo := s.expenseRepo.WithTx(q)
	// Keeps people from joining or leaving until the expense is saved.
	groupRepo := s.groupRepo.WithTx(q)
	if err := groupRepo.Lock(ctx, expense.GroupID); err != nil {
		return apperrors.DatabaseError("locking group", err)
	}
	if err := checkParticipants(ctx, groupRepo, expense, splits, before); err != nil {
		return err
	}
	// Together with the expense, so a tab can never stay open after it has been paid.
	version, hasShared, err := txRepo.CloseTab(ctx, expense.ID, expense.GroupID)
	if err != nil {
		return apperrors.DatabaseError("closing tab", err)
	}
	if expense.TabVersion != nil && *expense.TabVersion != version {
		return apperrors.TabChanged()
	}
	// An app from before shared plates counts one for each person, and would charge for all of them.
	if hasShared && !expense.KnowsSharedPlates && action == "added" {
		return apperrors.InvalidRequest("Something on this tab is shared. Close Unwise and open it again to split it right.")
	}
	if err := txRepo.Create(ctx, expense); err != nil {
		return apperrors.DatabaseError("creating expense", err)
	}

	for i := range expense.Payers {
		expense.Payers[i].ID = uuid.New().String()
		expense.Payers[i].ExpenseID = expense.ID
		if err := txRepo.CreatePayer(ctx, &expense.Payers[i]); err != nil {
			return apperrors.DatabaseError("creating expense payer", err)
		}
	}

	for i := range splits {
		splits[i].ID = uuid.New().String()
		splits[i].ExpenseID = expense.ID
		if err := txRepo.CreateSplit(ctx, &splits[i]); err != nil {
			return apperrors.DatabaseError("creating expense split", err)
		}
	}

	for i := range expense.ReceiptItems {
		expense.ReceiptItems[i].ID = uuid.New().String()
		expense.ReceiptItems[i].Position = i
		expense.ReceiptItems[i].ExpenseID = expense.ID
		if err := txRepo.CreateReceiptItem(ctx, &expense.ReceiptItems[i]); err != nil {
			return apperrors.DatabaseError("creating receipt item", err)
		}
		for j := range expense.ReceiptItems[i].Assignments {
			expense.ReceiptItems[i].Assignments[j].ID = uuid.New().String()
			expense.ReceiptItems[i].Assignments[j].ReceiptItemID = expense.ReceiptItems[i].ID
			if err := txRepo.CreateReceiptItemAssignment(ctx, &expense.ReceiptItems[i].Assignments[j]); err != nil {
				return apperrors.DatabaseError("creating receipt item assignment", err)
			}
		}
	}
	return recordChange(ctx, txRepo, action, userID, expense, nil, versionOf(expense, splits))
}

func (s *expenseService) Update(ctx context.Context, expenseID, userID string, expense *models.Expense, splits []models.ExpenseSplit) (*models.Expense, error) {
	zap.L().Info("Updating expense", zap.String("expense_id", expenseID), zap.String("user_id", userID))
	existingExpense, err := s.expenseRepo.GetByID(ctx, expenseID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			return nil, apperrors.ExpenseNotFound()
		}
		zap.L().Error("Failed to find existing expense for update", zap.String("expense_id", expenseID), zap.Error(err))
		return nil, apperrors.DatabaseError("getting expense", err)
	}

	if err := RequireGroupMembership(ctx, s.groupRepo, existingExpense.GroupID, userID); err != nil {
		return nil, err
	}
	expense.ID = expenseID
	expense.GroupID = existingExpense.GroupID
	if expense.Category == "" {
		expense.Category = existingExpense.Category
	}

	if expense.Type == "" {
		expense.Type = existingExpense.Type
	}

	if expense.Currency == "" {
		expense.Currency = existingExpense.Currency
	}
	expense.Currency, err = resolveCurrency(ctx, s.groupRepo, expense.GroupID, expense.Currency)
	if err != nil {
		return nil, err
	}

	if expense.DateISO.IsZero() {
		expense.DateISO = existingExpense.DateISO
		expense.Date = existingExpense.Date
		expense.Time = existingExpense.Time
	}

	// Pages from before discounts and taxes had their own items would silently drop them.
	if expense.Type == models.ExpenseTypeItemized && len(expense.ReceiptItems) > 0 && expense.Adjustments == nil && len(existingExpense.Adjustments) > 0 {
		return nil, apperrors.PageOutdated()
	}
	if len(expense.ReceiptItems) == 0 && expense.Type == models.ExpenseTypeItemized {
		expense.ReceiptItems, expense.Adjustments = existingExpense.ReceiptItems, existingExpense.Adjustments
	}

	if len(expense.Payers) == 0 {
		if expense.PaidByUserID == nil && existingExpense.PaidByUserID != nil {
			expense.PaidByUserID = existingExpense.PaidByUserID
		}
		if expense.PaidByUserID != nil {
			expense.Payers = []models.ExpensePayer{
				{
					ID:         uuid.New().String(),
					ExpenseID:  expense.ID,
					UserID:     *expense.PaidByUserID,
					AmountPaid: expense.TotalAmount,
				},
			}
		}
	}

	if err := s.validateExpenseAmounts(expense, splits); err != nil {
		return nil, err
	}
	if err := checkAdjustments(expense); err != nil {
		return nil, err
	}
	roundToCents(expense, splits)
	if err := checkWholeUnits(expense, splits, existingExpense); err != nil {
		return nil, err
	}

	err = s.db.WithTx(ctx, func(q database.Querier) error {
		txRepo := s.expenseRepo.WithTx(q)
		groupRepo := s.groupRepo.WithTx(q)
		if err := groupRepo.Lock(ctx, expense.GroupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		// Read again under the lock: a guest on this bill can have joined since.
		existing, err := txRepo.GetByID(ctx, expenseID)
		if apperrors.IsNotFoundError(err) {
			return apperrors.ExpenseNotFound()
		} else if err != nil {
			return apperrors.DatabaseError("getting expense", err)
		}
		expense.RecurringID = existing.RecurringID
		if err := checkParticipants(ctx, groupRepo, expense, splits, existing); err != nil {
			return err
		}

		// The version check below makes sure that this is still what the bill was.
		before := versionOf(existing, existing.Splits)
		if updated, err := txRepo.Update(ctx, expense); err != nil {
			return apperrors.DatabaseError("updating expense", err)
		} else if !updated {
			return apperrors.ExpenseChanged()
		}

		if err := txRepo.DeletePayers(ctx, expenseID); err != nil {
			return apperrors.DatabaseError("deleting existing payers", err)
		}

		for i := range expense.Payers {
			expense.Payers[i].ID = uuid.New().String()
			expense.Payers[i].ExpenseID = expenseID
			if err := txRepo.CreatePayer(ctx, &expense.Payers[i]); err != nil {
				return apperrors.DatabaseError("creating expense payer", err)
			}
		}

		if err := txRepo.DeleteSplits(ctx, expenseID); err != nil {
			return apperrors.DatabaseError("deleting existing splits", err)
		}

		for i := range splits {
			splits[i].ID = uuid.New().String()
			splits[i].ExpenseID = expenseID
			if err := txRepo.CreateSplit(ctx, &splits[i]); err != nil {
				return apperrors.DatabaseError("creating expense split", err)
			}
		}

		if err := txRepo.DeleteReceiptItems(ctx, expenseID); err != nil {
			return apperrors.DatabaseError("deleting existing receipt items", err)
		}

		known := map[string]bool{}
		for _, item := range existing.ReceiptItems {
			known[item.ID] = true
		}
		for i := range expense.ReceiptItems {
			// A line keeps its ID, so that what a guest picked stays on it.
			if id := expense.ReceiptItems[i].ID; known[id] {
				known[id] = false
			} else {
				expense.ReceiptItems[i].ID = uuid.New().String()
			}
			expense.ReceiptItems[i].Position = i
			expense.ReceiptItems[i].ExpenseID = expenseID
			if err := txRepo.CreateReceiptItem(ctx, &expense.ReceiptItems[i]); err != nil {
				return apperrors.DatabaseError("creating receipt item", err)
			}
			for j := range expense.ReceiptItems[i].Assignments {
				expense.ReceiptItems[i].Assignments[j].ID = uuid.New().String()
				expense.ReceiptItems[i].Assignments[j].ReceiptItemID = expense.ReceiptItems[i].ID
				if err := txRepo.CreateReceiptItemAssignment(ctx, &expense.ReceiptItems[i].Assignments[j]); err != nil {
					return apperrors.DatabaseError("creating receipt item assignment", err)
				}
			}
		}
		// Several guests can have said what they had. Saving one of them must not lose the others.
		if slices.EqualFunc(existing.ReceiptItems, expense.ReceiptItems, func(a, b models.ReceiptItem) bool { return a.ID == b.ID && a.Name == b.Name && a.Price == b.Price }) {
			if err := txRepo.KeepClaims(ctx, expenseID, existing.UpdatedAt); err != nil {
				return apperrors.DatabaseError("keeping claims", err)
			}
		}
		return recordChange(ctx, txRepo, "edited", userID, expense, before, versionOf(expense, splits))
	})

	if err != nil {
		zap.L().Error("Failed to update expense transactionally", zap.String("expense_id", expenseID), zap.Error(err))
		return nil, err
	}

	zap.L().Info("Expense updated successfully", zap.String("expense_id", expenseID), zap.Float64("new_amount", expense.TotalAmount))
	return s.expenseRepo.GetByID(ctx, expenseID)
}

func (s *expenseService) validateExpenseAmounts(expense *models.Expense, splits []models.ExpenseSplit) error {
	totalPaid := 0.0
	for _, payer := range expense.Payers {
		totalPaid += payer.AmountPaid
	}
	roundedTotalPaid := math.Round(totalPaid*RoundingFactor) / RoundingFactor
	roundedTotalAmount := math.Round(expense.TotalAmount*RoundingFactor) / RoundingFactor

	if math.Abs(roundedTotalPaid-roundedTotalAmount) > AmountTolerance {
		zap.L().Warn("Expense validation failed: amount mismatch (payers)",
			zap.Float64("total_paid", roundedTotalPaid),
			zap.Float64("total_amount", roundedTotalAmount))
		return apperrors.AmountMismatch(roundedTotalPaid, roundedTotalAmount, "payer")
	}

	totalSplit := 0.0
	for _, split := range splits {
		totalSplit += split.Amount
	}
	roundedTotalSplit := math.Round(totalSplit*RoundingFactor) / RoundingFactor

	if math.Abs(roundedTotalSplit-roundedTotalAmount) > AmountTolerance {
		zap.L().Warn("Expense validation failed: amount mismatch (splits)",
			zap.Float64("total_split", roundedTotalSplit),
			zap.Float64("total_amount", roundedTotalAmount))
		return apperrors.AmountMismatch(roundedTotalSplit, roundedTotalAmount, "split")
	}

	return nil
}

func (s *expenseService) Delete(ctx context.Context, expenseID, userID string) error {
	zap.L().Info("Deleting expense", zap.String("expense_id", expenseID), zap.String("user_id", userID))
	expense, err := s.expenseRepo.GetByID(ctx, expenseID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			return apperrors.ExpenseNotFound()
		}
		zap.L().Error("Failed to find expense for deletion", zap.String("expense_id", expenseID), zap.Error(err))
		return apperrors.DatabaseError("getting expense", err)
	}

	if err := RequireGroupMembership(ctx, s.groupRepo, expense.GroupID, userID); err != nil {
		return err
	}

	err = s.db.WithTx(ctx, func(q database.Querier) error { return s.deleteAndRecord(ctx, q, expense, userID) })
	if err != nil {
		zap.L().Error("Failed to delete expense record", zap.String("expense_id", expenseID), zap.Error(err))
		return err
	}

	zap.L().Info("Expense deleted successfully", zap.String("expense_id", expenseID))
	return nil
}

const maxAdjustments = 50

func checkAdjustments(expense *models.Expense) error {
	if len(expense.Adjustments) > maxAdjustments {
		return apperrors.InvalidRequest("This bill has too many discounts and taxes.")
	}
	for _, a := range expense.Adjustments {
		isKnown := a.Kind == "discount" || a.Kind == "charge" || a.Kind == "tax"
		// Written so that it also refuses NaN.
		isValid := a.Amount >= 0 && a.Amount <= 1e12 && (a.Percent == nil || *a.Percent >= 0 && *a.Percent <= 1000)
		isOnBill := !slices.ContainsFunc(a.Items, func(i int) bool { return i < 0 || i >= len(expense.ReceiptItems) })
		if !isKnown || !isValid || !isOnBill || utf8.RuneCountInString(a.Name) > MaxDescriptionLength {
			return apperrors.InvalidRequest("One of the discounts or taxes is not valid.")
		}
	}
	return nil
}

// checkParticipants stops money from being recorded against people outside the group.
// People who left can stay on an expense they were already part of.
func checkParticipants(ctx context.Context, groupRepo repository.GroupRepository, expense *models.Expense, splits []models.ExpenseSplit, existing *models.Expense) error {
	members, err := groupRepo.GetMembers(ctx, expense.GroupID)
	if err != nil {
		return apperrors.DatabaseError("getting group members", err)
	}
	allowed := make(map[string]bool)
	for _, member := range members {
		allowed[member.ID] = true
	}
	if existing != nil {
		for _, payer := range existing.Payers {
			allowed[payer.UserID] = true
		}
		for _, split := range existing.Splits {
			allowed[split.UserID] = true
		}
		for _, item := range existing.ReceiptItems {
			for _, assignment := range item.Assignments {
				allowed[assignment.UserID] = true
			}
		}
	}

	paid, owes := make(map[string]bool), make(map[string]bool)
	for _, payer := range expense.Payers {
		if !allowed[payer.UserID] || paid[payer.UserID] || payer.AmountPaid < 0 {
			return apperrors.InvalidRequest("Everyone who paid must be in the group, once, with an amount.")
		}
		paid[payer.UserID] = true
	}
	for _, split := range splits {
		if !allowed[split.UserID] || owes[split.UserID] || split.Amount < 0 {
			return apperrors.InvalidRequest("Everyone in the split must be in the group, once, with an amount.")
		}
		owes[split.UserID] = true
	}
	for _, item := range expense.ReceiptItems {
		for _, assignment := range item.Assignments {
			if !allowed[assignment.UserID] {
				return apperrors.InvalidRequest("Receipt items can only be assigned to people in the group.")
			}
		}
	}
	if expense.Category != models.TransactionCategoryExpense && (len(expense.Payers) != 1 || len(splits) != 1 || paid[splits[0].UserID]) {
		return apperrors.InvalidRequest("A payment needs one payer and a different recipient.")
	}

	// The single payer is also stored on the expense itself, where it decides "you paid" or
	// "you received".
	expense.PaidByUserID = nil
	if len(expense.Payers) == 1 {
		expense.PaidByUserID = &expense.Payers[0].UserID
	}
	return nil
}

// roundToCents makes stored amounts add up exactly. Shares such as 49.995 would each be
// rounded by the database and leave a cent that nobody owes and nobody can settle.
func roundToCents(expense *models.Expense, splits []models.ExpenseSplit) {
	total := math.Round(expense.TotalAmount * RoundingFactor)
	expense.TotalAmount = total / RoundingFactor

	round := func(n int, amount func(i int) *float64) {
		left := total
		order, fractions := make([]int, n), make([]float64, n)
		for i := range n {
			exact := *amount(i) * RoundingFactor
			cents := math.Floor(exact + 1e-6)
			order[i], fractions[i] = i, exact-cents
			left -= cents
			*amount(i) = cents / RoundingFactor
		}
		// Whoever lost the most to rounding down gets a cent back first.
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(fractions[b], fractions[a]) })
		for _, i := range order {
			if left < 1 {
				return
			}
			*amount(i) = math.Round(*amount(i)*RoundingFactor+1) / RoundingFactor
			left--
		}
	}
	round(len(expense.Payers), func(i int) *float64 { return &expense.Payers[i].AmountPaid })
	round(len(splits), func(i int) *float64 { return &splits[i].Amount })
}

func (s *expenseService) Search(ctx context.Context, userID, text string, limit int) ([]models.SearchResult, error) {
	results, err := s.expenseRepo.Search(ctx, userID, text, limit)
	if err != nil {
		return nil, apperrors.DatabaseError("searching expenses", err)
	}
	return results, nil
}
