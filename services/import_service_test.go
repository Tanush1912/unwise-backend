package services

import (
	"slices"
	"testing"
	"time"

	"unwise-backend/models"
	"unwise-backend/repository"
)

func TestRepeatedImport(t *testing.T) {
	day := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	row := func(description string, cost float64) SplitwiseRow {
		return SplitwiseRow{Date: day, Description: description, Cost: cost, Currency: "GBP"}
	}
	bill := func(now, first string, amount, firstAmount float64) repository.KnownBill {
		return repository.KnownBill{Date: "2026-10-03", Description: now, Amount: amount, Currency: "GBP", FirstDate: "2026-10-03", FirstDescription: first, FirstAmount: firstAmount, FirstCurrency: "GBP"}
	}
	file := []SplitwiseRow{row("Coffee", 3), row("Coffee", 3), row("Rail, outbound", 30)}
	for name, test := range map[string]struct {
		known []repository.KnownBill
		want  []bool
	}{
		"a new group takes equal rows as they are": {nil, []bool{false, false, false}},
		"the same file again":                      {[]repository.KnownBill{bill("Coffee", "Coffee", 3, 3), bill("coffee ", "Coffee", 3, 3), bill("Rail, outbound", "Rail, outbound", 30, 30)}, []bool{true, true, true}},
		"one coffee is there, two are in the file": {[]repository.KnownBill{bill("Coffee", "Coffee", 3, 3)}, []bool{true, false, false}},
		"a bill that was corrected since":          {[]repository.KnownBill{bill("Train to Bath", "Rail, outbound", 28, 30)}, []bool{false, false, true}},
		"the same name for another amount":         {[]repository.KnownBill{bill("Coffee", "Coffee", 4, 4)}, []bool{false, false, false}},
	} {
		if got := findRepeated(file, test.known); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %v, want %v", name, got, test.want)
		}
	}
}

func TestWholeUnits(t *testing.T) {
	bill := func(currency string, total, a, b float64) (*models.Expense, []models.ExpenseSplit) {
		splits := []models.ExpenseSplit{{UserID: "a", Amount: a}, {UserID: "b", Amount: b}}
		return &models.Expense{Currency: currency, TotalAmount: total, Payers: []models.ExpensePayer{{UserID: "a", AmountPaid: total}}, Splits: splits}, splits
	}
	old, _ := bill("JPY", 100.5, 50.25, 50.25)
	for name, test := range map[string]struct {
		currency    string
		total, a, b float64
		existing    *models.Expense
		isFine      bool
	}{
		"whole yen":                     {"JPY", 101, 51, 50, nil, true},
		"a fraction of a yen":           {"JPY", 100.5, 50.25, 50.25, nil, false},
		"whole total, uneven shares":    {"JPY", 101, 50.5, 50.5, nil, false},
		"pounds have pennies":           {"GBP", 100.5, 50.25, 50.25, nil, true},
		"an old bill gets another name": {"JPY", 100.5, 50.25, 50.25, old, true},
		"an old bill gets a new amount": {"JPY", 100.7, 50.35, 50.35, old, false},
	} {
		expense, splits := bill(test.currency, test.total, test.a, test.b)
		if err := checkWholeUnits(expense, splits, test.existing); (err == nil) != test.isFine {
			t.Errorf("%s: %v", name, err)
		}
	}
}
