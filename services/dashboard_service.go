package services

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

type DashboardService interface {
	GetDashboard(ctx context.Context, userID, email, name string) (*models.DashboardResponse, error)
}

type dashboardService struct {
	userRepo    repository.UserRepository
	groupRepo   repository.GroupRepository
	expenseRepo repository.ExpenseRepository
	userService UserService
}

func NewDashboardService(userRepo repository.UserRepository, groupRepo repository.GroupRepository, expenseRepo repository.ExpenseRepository, userService UserService) DashboardService {
	return &dashboardService{
		userRepo:    userRepo,
		groupRepo:   groupRepo,
		expenseRepo: expenseRepo,
		userService: userService,
	}
}

func (s *dashboardService) GetDashboard(ctx context.Context, userID, email, name string) (*models.DashboardResponse, error) {
	zap.L().Debug("Fetching dashboard data", zap.String("user_id", userID))
	// Asked at the same time, because this is the first thing that everyone waits for.
	var (
		user           *models.User
		groups         = []models.DashboardGroup{}
		groupBalances  map[string][]models.CurrencyAmount
		recentExpenses []models.Expense
		allPayers      map[string][]models.ExpensePayer
		allSplits      map[string][]models.ExpenseSplit
		names          map[string]string
	)
	work, ctx := errgroup.WithContext(ctx)
	work.Go(func() (err error) {
		if user, err = s.userService.EnsureUser(ctx, userID, email, name); err != nil {
			return apperrors.InternalError(fmt.Errorf("ensuring user exists: %w", err))
		}
		return nil
	})
	work.Go(func() error {
		found, err := s.groupRepo.GetGroupsWithLastActivity(ctx, userID)
		if err != nil {
			return apperrors.DatabaseError("getting groups with last activity", err)
		}
		groups = append(groups, found...)
		groupIDs := make([]string, len(groups))
		for i, g := range groups {
			groupIDs[i] = g.ID
		}
		if groupBalances, err = s.expenseRepo.GetGroupBalancesByUserID(ctx, userID, groupIDs); err != nil {
			return apperrors.DatabaseError("getting group balances", err)
		}
		return s.addPartners(ctx, userID, groupIDs, groupBalances)
	})
	work.Go(func() (err error) {
		if recentExpenses, err = s.expenseRepo.GetRecentTransactionsForUser(ctx, userID, RecentTransactionsLimit); err != nil {
			return apperrors.DatabaseError("getting recent transactions", err)
		}
		ids := make([]string, len(recentExpenses))
		for i, e := range recentExpenses {
			ids[i] = e.ID
		}
		if allPayers, err = s.expenseRepo.GetPayersByExpenseIDs(ctx, ids); err != nil {
			return apperrors.DatabaseError("getting payers", err)
		}
		if allSplits, err = s.expenseRepo.GetSplitsByExpenseIDs(ctx, ids); err != nil {
			return apperrors.DatabaseError("getting splits", err)
		}
		payerIDs := []string{}
		for _, payers := range allPayers {
			for _, payer := range payers {
				payerIDs = append(payerIDs, payer.UserID)
			}
		}
		if names, err = s.expenseRepo.GetNames(ctx, payerIDs); err != nil {
			return apperrors.DatabaseError("getting names", err)
		}
		return nil
	})
	if err := work.Wait(); err != nil {
		zap.L().Error("Failed to load the dashboard", zap.String("user_id", userID), zap.Error(err))
		return nil, err
	}

	totalBalances, oweBalances, owedBalances := totalsOf(groupBalances)
	for i := range groups {
		groups[i].Balances = groupBalances[groups[i].ID]
		groups[i].IsSettled = groups[i].IsSettled && len(groups[i].Balances) == 0
		for _, b := range groups[i].Balances {
			if b.Currency == groups[i].Currency {
				groups[i].MyBalanceInGroup = b.Amount
			}
		}
	}

	recentActivity := make([]models.DashboardActivity, 0, len(recentExpenses))
	for _, expense := range recentExpenses {
		payers := allPayers[expense.ID]
		splits := allSplits[expense.ID]
		actionText := s.generateActionTextOptimized(expense, userID, payers, splits)

		recentActivity = append(recentActivity, models.DashboardActivity{
			ID:              expense.ID,
			Description:     expense.Description,
			Amount:          expense.TotalAmount,
			Currency:        expense.Currency,
			Type:            string(expense.Category),
			ActionText:      actionText,
			ReceiptImageURL: expense.ReceiptImageURL,
			CreatedAt:       expense.CreatedAt,
			Date:            expense.DateISO,
			Day:             expense.Date,
			UserNet:         netOf(userID, payers, splits),
			PaidBy:          paidBy(userID, payers, names),
			IsInvolved: slices.ContainsFunc(payers, func(p models.ExpensePayer) bool { return p.UserID == userID }) ||
				slices.ContainsFunc(splits, func(s models.ExpenseSplit) bool { return s.UserID == userID && s.Amount != 0 }),
		})
	}

	var legacyNet, legacyOwe, legacyOwed float64
	for _, b := range totalBalances {
		if b.Currency == "INR" {
			legacyNet = b.Amount
			break
		}
	}
	for _, b := range oweBalances {
		if b.Currency == "INR" {
			legacyOwe = b.Amount
			break
		}
	}
	for _, b := range owedBalances {
		if b.Currency == "INR" {
			legacyOwed = b.Amount
			break
		}
	}

	zap.L().Info("Dashboard data fetched successfully",
		zap.String("user_id", userID),
		zap.Int("num_groups", len(groups)),
		zap.Int("num_currencies", len(totalBalances)))

	return &models.DashboardResponse{
		User: models.DashboardUserInfo{
			ID:        user.ID,
			Name:      user.Name,
			AvatarURL: user.AvatarURL,
		},
		Metrics: models.DashboardMetrics{
			TotalNetBalance: math.Round(legacyNet*RoundingFactor) / RoundingFactor,
			TotalYouOwe:     math.Round(legacyOwe*RoundingFactor) / RoundingFactor,
			TotalYouAreOwed: math.Round(legacyOwed*RoundingFactor) / RoundingFactor,
			TotalBalances:   totalBalances,
			BalancesOwe:     oweBalances,
			BalancesOwed:    owedBalances,
		},
		Groups:         groups,
		RecentActivity: recentActivity,
	}, nil
}

// netOf is what a bill changed for someone: positive when they paid more than their share.
func netOf(userID string, payers []models.ExpensePayer, splits []models.ExpenseSplit) float64 {
	net := 0.0
	for _, payer := range payers {
		if payer.UserID == userID {
			net += payer.AmountPaid
		}
	}
	for _, split := range splits {
		if split.UserID == userID {
			net -= split.Amount
		}
	}
	return math.Round(net*RoundingFactor) / RoundingFactor
}

// paidBy names everyone who paid, "You" first, unless there are too many to read.
func paidBy(userID string, payers []models.ExpensePayer, names map[string]string) string {
	list := []string{}
	for _, payer := range payers {
		if payer.UserID == userID {
			list = slices.Insert(list, 0, "You")
		} else {
			list = append(list, cmp.Or(publicName(names[payer.UserID]), "Someone who left"))
		}
	}
	if len(list) > 2 {
		return fmt.Sprintf("%d people", len(list))
	}
	return strings.Join(list, " and ")
}

func (s *dashboardService) generateActionTextOptimized(expense models.Expense, userID string, payers []models.ExpensePayer, splits []models.ExpenseSplit) string {
	var userPaidAmount float64
	for _, payer := range payers {
		if payer.UserID == userID {
			userPaidAmount += payer.AmountPaid
		}
	}

	var userShareAmount float64
	for _, split := range splits {
		if split.UserID == userID {
			userShareAmount += split.Amount
		}
	}

	netAmount := userPaidAmount - userShareAmount

	switch expense.Category {
	case models.TransactionCategoryPayment, models.TransactionCategoryRepayment:
		switch {
		case userPaidAmount > 0:
			return "You paid " + formatMoney(userPaidAmount, expense.Currency)
		case userShareAmount > 0:
			return "You received " + formatMoney(userShareAmount, expense.Currency)
		}
		return "Between others"

	case models.TransactionCategoryExpense:
		if math.Abs(netAmount) < BalanceThreshold {
			return "You are settled"
		} else if netAmount > 0 {
			return "You lent " + formatMoney(netAmount, expense.Currency)
		}
		return "You borrowed " + formatMoney(math.Abs(netAmount), expense.Currency)

	default:
		return expense.Description
	}
}

// addPartners shows what a couple owes together in the groups where the user settles with someone.
func (s *dashboardService) addPartners(ctx context.Context, userID string, groupIDs []string, balances map[string][]models.CurrencyAmount) error {
	pairs, err := s.groupRepo.GetCouples(ctx, groupIDs)
	if err != nil {
		return apperrors.DatabaseError("getting couples", err)
	}
	for groupID, pair := range pairs {
		if couples(pair).partnerOf(userID) == "" {
			continue
		}
		members, err := s.expenseRepo.GetGroupMemberBalances(ctx, groupID)
		if err != nil {
			return apperrors.DatabaseError("getting group member balances", err)
		}
		balances[groupID] = nil
		together := couples(pair).combine(members, userID)[userID]
		for _, currency := range slices.Sorted(maps.Keys(together)) {
			if math.Abs(together[currency]) >= BalanceThreshold {
				balances[groupID] = append(balances[groupID], models.CurrencyAmount{Currency: currency, Amount: together[currency]})
			}
		}
	}
	return nil
}

// totalsOf adds up the groups per currency: everything, what is owed, and what others owe.
func totalsOf(groups map[string][]models.CurrencyAmount) (total, owe, owed []models.CurrencyAmount) {
	sums := map[string][3]float64{}
	for _, balances := range groups {
		for _, b := range balances {
			sum := sums[b.Currency]
			sum[0] += b.Amount
			if b.Amount < 0 {
				sum[1] -= b.Amount
			} else {
				sum[2] += b.Amount
			}
			sums[b.Currency] = sum
		}
	}
	for _, currency := range slices.Sorted(maps.Keys(sums)) {
		for i, list := range []*[]models.CurrencyAmount{&total, &owe, &owed} {
			if math.Abs(sums[currency][i]) >= BalanceThreshold {
				*list = append(*list, models.CurrencyAmount{Currency: currency, Amount: sums[currency][i]})
			}
		}
	}
	return total, owe, owed
}
