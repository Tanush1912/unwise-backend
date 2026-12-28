package services

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"go.uber.org/zap"
)

const maxGroupHistory = 200

func versionOf(expense *models.Expense, splits []models.ExpenseSplit) *models.ExpenseVersion {
	v := &models.ExpenseVersion{
		Description: expense.Description, Amount: expense.TotalAmount, Currency: expense.Currency,
		DateISO: expense.DateISO.UTC().Truncate(time.Microsecond), Date: expense.Date,
		// The database adds seconds.
		Time: expense.Time[:min(len(expense.Time), len("15:04"))],
		Type: expense.Type, Category: expense.Category, ReceiptImageURL: expense.ReceiptImageURL,
		Tax: expense.Tax, CGST: expense.CGST, SGST: expense.SGST, ServiceCharge: expense.ServiceCharge,
		Payers: []models.VersionShare{}, Splits: []models.VersionShare{}, Items: []models.VersionItem{}, Adjustments: expense.Adjustments, RecurringID: expense.RecurringID,
	}
	for _, p := range expense.Payers {
		v.Payers = append(v.Payers, models.VersionShare{UserID: p.UserID, Amount: p.AmountPaid})
	}
	for _, s := range splits {
		v.Splits = append(v.Splits, models.VersionShare{UserID: s.UserID, Amount: s.Amount, Percentage: s.Percentage, Shares: s.Shares})
	}
	for _, item := range expense.ReceiptItems {
		people := []string{}
		for _, a := range item.Assignments {
			people = append(people, a.UserID)
		}
		slices.Sort(people)
		v.Items = append(v.Items, models.VersionItem{Name: item.Name, Price: item.Price, People: people})
	}
	byUser := func(a, b models.VersionShare) int { return cmp.Compare(a.UserID, b.UserID) }
	slices.SortFunc(v.Payers, byUser)
	slices.SortFunc(v.Splits, byUser)
	return v
}

// recordChange belongs in the transaction that makes the change, so neither exists without the other.
func recordChange(ctx context.Context, repo repository.ExpenseRepository, action, userID string, expense *models.Expense, before, after *models.ExpenseVersion) error {
	if before != nil && after != nil {
		was, _ := json.Marshal(before)
		is, _ := json.Marshal(after)
		if bytes.Equal(was, is) {
			return nil
		}
	}
	err := repo.AddHistory(ctx, models.ExpenseEvent{ExpenseID: expense.ID, GroupID: expense.GroupID, UserID: userID, Action: action, Before: before, After: after})
	if err != nil {
		return apperrors.DatabaseError("recording history", err)
	}
	return nil
}

// History also works for a bill that was deleted.
func (s *expenseService) History(ctx context.Context, expenseID, userID string) (*models.ExpenseHistory, error) {
	events, err := s.expenseRepo.GetHistory(ctx, expenseID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting history", err)
	}
	expense, err := s.expenseRepo.GetByID(ctx, expenseID)
	if err != nil && !apperrors.IsNotFoundError(err) {
		return nil, apperrors.DatabaseError("getting expense", err)
	}
	history := &models.ExpenseHistory{Events: events, Exists: err == nil}
	switch {
	case history.Exists:
		history.GroupID, history.CreatedAt = expense.GroupID, &expense.CreatedAt
	case len(events) > 0:
		history.GroupID = events[0].GroupID
	default:
		return nil, apperrors.ExpenseNotFound()
	}
	if err := RequireGroupMembership(ctx, s.groupRepo, history.GroupID, userID); err != nil {
		return nil, err
	}
	return history, s.addNames(ctx, history)
}

func (s *expenseService) GroupHistory(ctx context.Context, groupID, userID string) (*models.ExpenseHistory, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	events, err := s.expenseRepo.GetGroupHistory(ctx, groupID, maxGroupHistory)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group history", err)
	}
	history := &models.ExpenseHistory{GroupID: groupID, Events: events}
	return history, s.addNames(ctx, history)
}

// addNames covers people who have left the group too.
func (s *expenseService) addNames(ctx context.Context, history *models.ExpenseHistory) error {
	ids := map[string]bool{}
	for _, event := range history.Events {
		ids[event.UserID] = true
		for _, v := range []*models.ExpenseVersion{event.Before, event.After} {
			if v == nil {
				continue
			}
			for _, share := range slices.Concat(v.Payers, v.Splits) {
				ids[share.UserID] = true
			}
			for _, item := range v.Items {
				for _, id := range item.People {
					ids[id] = true
				}
			}
		}
	}
	names, err := s.expenseRepo.GetNames(ctx, slices.Collect(maps.Keys(ids)))
	if err != nil {
		return apperrors.DatabaseError("getting names", err)
	}
	for id, name := range names {
		names[id] = publicName(name)
	}
	history.Names = names
	return nil
}

// Restore puts a deleted bill back as it was.
func (s *expenseService) Restore(ctx context.Context, expenseID, userID string) (*models.Expense, error) {
	events, err := s.expenseRepo.GetHistory(ctx, expenseID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting history", err)
	}
	if len(events) == 0 {
		return nil, apperrors.ExpenseNotFound()
	}
	if err := RequireGroupMembership(ctx, s.groupRepo, events[0].GroupID, userID); err != nil {
		return nil, err
	}
	v := events[0].Before
	if events[0].Action != "deleted" || v == nil {
		return nil, apperrors.InvalidRequest("This bill is not deleted.")
	}
	expense, splits := withoutRepeats(v).Expense(expenseID, events[0].GroupID)
	// Everyone who was on it can be on it again, even if they have left since.
	before := *expense
	before.Splits = splits
	restored, err := s.create(ctx, userID, expense, splits, "restored", &before)
	if err != nil || v.ChosenCategory == "" {
		return restored, err
	}
	// The bill is back either way, and a category can be chosen again.
	if err := s.expenseRepo.ChooseCategory(ctx, expenseID, v.ChosenCategory); err != nil {
		zap.L().Error("Could not restore a category", zap.String("expense_id", expenseID), zap.Error(err))
	}
	return restored, nil
}

// SetAside records a version of a bill that did not become the bill.
func (s *expenseService) SetAside(ctx context.Context, expenseID, userID string, expense *models.Expense, splits []models.ExpenseSplit) error {
	current, err := s.GetByID(ctx, expenseID, userID)
	if err != nil {
		return err
	}
	expense.ID, expense.GroupID, expense.Category, expense.RecurringID = current.ID, current.GroupID, current.Category, current.RecurringID
	if expense.DateISO.IsZero() {
		expense.DateISO, expense.Date, expense.Time = current.DateISO, current.Date, current.Time
	}
	if expense.Currency, err = resolveCurrency(ctx, s.groupRepo, expense.GroupID, expense.Currency); err != nil {
		return err
	}
	if err := s.validateExpenseAmounts(expense, splits); err != nil {
		return err
	}
	if err := checkAdjustments(expense); err != nil {
		return err
	}
	if err := checkParticipants(ctx, s.groupRepo, expense, splits, current); err != nil {
		return err
	}
	roundToCents(expense, splits)
	return recordChange(ctx, s.expenseRepo, "set_aside", userID, expense, versionOf(current, current.Splits), versionOf(expense, splits))
}

// withoutRepeats lists everyone once. Someone who took over the place of a guest can be on an older
// version twice.
func withoutRepeats(v *models.ExpenseVersion) *models.ExpenseVersion {
	once := *v
	once.Payers, once.Splits = mergeShares(v.Payers), mergeShares(v.Splits)
	once.Items = slices.Clone(v.Items)
	for i, item := range once.Items {
		once.Items[i].People = slices.Compact(slices.Sorted(slices.Values(item.People)))
	}
	return &once
}

// mergeShares adds up the shares of someone who took over the place of a guest on the same bill.
func mergeShares(shares []models.VersionShare) []models.VersionShare {
	add := func(a, b *float64) *float64 {
		if a == nil || b == nil {
			return cmp.Or(a, b)
		}
		sum := *a + *b
		return &sum
	}
	merged := []models.VersionShare{}
	for _, share := range shares {
		i := slices.IndexFunc(merged, func(m models.VersionShare) bool { return m.UserID == share.UserID })
		if i < 0 {
			merged = append(merged, share)
			continue
		}
		merged[i].Amount += share.Amount
		merged[i].Percentage, merged[i].Shares = add(merged[i].Percentage, share.Percentage), add(merged[i].Shares, share.Shares)
	}
	return merged
}

func (s *expenseService) deleteAndRecord(ctx context.Context, q database.Querier, expense *models.Expense, userID string) error {
	txRepo := s.expenseRepo.WithTx(q)
	if err := s.groupRepo.WithTx(q).Lock(ctx, expense.GroupID); err != nil {
		return apperrors.DatabaseError("locking group", err)
	}
	// Read again under the lock: this is what gets deleted, and what can be put back.
	current, err := txRepo.GetByID(ctx, expense.ID)
	if apperrors.IsNotFoundError(err) {
		return apperrors.ExpenseNotFound()
	} else if err != nil {
		return apperrors.DatabaseError("getting expense", err)
	}
	before := versionOf(current, current.Splits)
	if before.ChosenCategory, err = txRepo.GetChosenCategory(ctx, expense.ID); err != nil {
		return apperrors.DatabaseError("getting category", err)
	}
	if err := txRepo.Delete(ctx, expense.ID); err != nil {
		return apperrors.DatabaseError("deleting expense", err)
	}
	return recordChange(ctx, txRepo, "deleted", userID, current, before, nil)
}
