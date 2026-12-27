package services

import (
	"context"
	"math"
	"slices"
	"time"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"
)

const (
	maxBudget     = 1e12
	maxBudgetDays = 366
)

type BudgetService struct {
	expenseRepo repository.ExpenseRepository
	groupRepo   repository.GroupRepository
	rates       *RateService
}

func NewBudgetService(expenseRepo repository.ExpenseRepository, groupRepo repository.GroupRepository, rates *RateService) *BudgetService {
	return &BudgetService{expenseRepo: expenseRepo, groupRepo: groupRepo, rates: rates}
}

func (s *BudgetService) GroupForMember(ctx context.Context, groupID, userID string) (string, error) {
	return groupID, RequireGroupMembership(ctx, s.groupRepo, groupID, userID)
}

// Get returns nil when the group has no budget.
func (s *BudgetService) Get(ctx context.Context, groupID string) (*models.BudgetStatus, error) {
	budget, err := s.groupRepo.GetBudget(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting budget", err)
	}
	if budget == nil {
		return nil, nil
	}
	transactions, err := s.expenseRepo.GetTransactionsByGroupID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting transactions", err)
	}

	from := budget.From
	if budget.CountsEarlier {
		from = ""
	}
	bills := billsBetween(transactions, from, budget.To)
	convert := func(amount float64, _ string) (float64, error) { return amount, nil }
	isMixed := slices.ContainsFunc(bills, func(b models.Transaction) bool { return b.Currency != budget.Currency })
	if isMixed {
		if convert, err = s.rates.Converter(ctx, budget.Currency); err != nil {
			return nil, apperrors.ExchangeRatesUnavailable(err)
		}
	}
	status, err := budgetStatus(*budget, bills, convert)
	if err != nil {
		return nil, apperrors.ExchangeRatesUnavailable(err)
	}
	status.IsEstimate = isMixed
	return status, nil
}

// budgetStatus leaves what is safe to spend today to the app, because only the phone knows which
// day it is where the group is.
func budgetStatus(budget models.Budget, bills []models.Transaction, convert func(float64, string) (float64, error)) (*models.BudgetStatus, error) {
	status := &models.BudgetStatus{Budget: budget, Days: map[string]float64{}}
	for _, bill := range bills {
		amount, err := convert(bill.TotalAmount, bill.Currency)
		if err != nil {
			return nil, err
		}
		status.Spent += amount
		status.Days[bill.Date] += amount
	}
	status.Spent = math.Round(status.Spent*RoundingFactor) / RoundingFactor
	for date, amount := range status.Days {
		status.Days[date] = math.Round(amount*RoundingFactor) / RoundingFactor
	}
	return status, nil
}

func (s *BudgetService) Set(ctx context.Context, groupID string, budget models.Budget) error {
	// Written so that it also refuses NaN.
	if !(budget.Amount > 0 && budget.Amount <= maxBudget) {
		return apperrors.InvalidRequest("A budget has to be more than zero.")
	}
	if _, ok := currencySymbols[budget.Currency]; !ok {
		return apperrors.InvalidRequest("Unsupported currency.")
	}
	for _, date := range []string{budget.From, budget.To} {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return apperrors.InvalidRequest("Dates look like 2026-12-31.")
		}
	}
	if days := daysBetween(budget.From, budget.To) + 1; days < 1 || days > maxBudgetDays {
		return apperrors.InvalidRequest("A budget lasts between a day and a year.")
	}
	if err := s.groupRepo.SetBudget(ctx, groupID, &budget); err != nil {
		return apperrors.DatabaseError("setting budget", err)
	}
	return nil
}

func (s *BudgetService) Clear(ctx context.Context, groupID string) error {
	if err := s.groupRepo.SetBudget(ctx, groupID, nil); err != nil {
		return apperrors.DatabaseError("clearing budget", err)
	}
	return nil
}
