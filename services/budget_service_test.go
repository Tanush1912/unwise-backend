package services

import (
	"testing"

	"unwise-backend/models"
)

func TestBudgetCountsBillsButNotRepayments(t *testing.T) {
	bill := func(date string, amount float64, currency string, category models.TransactionCategory) models.Transaction {
		return models.Transaction{Expense: models.Expense{Date: date, TotalAmount: amount, Currency: currency, Category: category}}
	}
	transactions := []models.Transaction{
		bill("2026-12-01", 500, "INR", models.TransactionCategoryExpense),
		bill("2026-12-29", 10, "EUR", models.TransactionCategoryExpense),
		bill("2026-12-29", 50, "INR", models.TransactionCategoryExpense),
		bill("2026-12-30", 900, "INR", models.TransactionCategoryRepayment),
		bill("2027-01-05", 70, "INR", models.TransactionCategoryExpense),
	}
	rate := func(amount float64, from string) (float64, error) {
		if from == "EUR" {
			return amount * 100, nil
		}
		return amount, nil
	}
	budget := models.Budget{From: "2026-12-28", To: "2027-01-02"}
	for from, want := range map[string]float64{budget.From: 1050, "": 1550} {
		status, err := budgetStatus(budget, billsBetween(transactions, from, budget.To), rate)
		if err != nil || status.Spent != want || status.Days["2026-12-29"] != 1050 {
			t.Errorf("from %q: got %+v, %v, want %v spent", from, status, err, want)
		}
	}
}
