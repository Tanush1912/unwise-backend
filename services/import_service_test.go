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
	// Ada paid for both, unless Ben did.
	row := func(description string, cost, ada float64) SplitwiseRow {
		return SplitwiseRow{Date: day, Description: description, Cost: cost, Currency: "GBP", Balances: map[string]float64{"Ada": ada, "Ben": -ada}}
	}
	version := func(description string, amount float64, payer string) models.ExpenseVersion {
		return models.ExpenseVersion{Date: "2026-10-03", Description: description, Amount: amount, Currency: "GBP",
			Payers: []models.VersionShare{{UserID: payer, Amount: amount}}, Splits: []models.VersionShare{{UserID: "a", Amount: amount / 2}, {UserID: "b", Amount: amount / 2}}}
	}
	same := func(v models.ExpenseVersion) repository.KnownBill { return repository.KnownBill{Now: v, First: v} }
	coffee, rail := version("Coffee", 4, "a"), version("Rail, outbound", 30, "a")
	file := []SplitwiseRow{row("Coffee", 4, 2), row("Coffee", 4, 2), row("Rail, outbound", 30, 15)}
	members := []models.User{{ID: "a", Name: "Ada"}, {ID: "b", Name: "Ben"}}
	for name, test := range map[string]struct {
		file  []SplitwiseRow
		known []repository.KnownBill
		want  []bool
	}{
		"a new group takes equal rows as they are": {file, nil, []bool{false, false, false}},
		"the same file again":                      {file, []repository.KnownBill{same(coffee), same(version("coffee ", 4, "a")), same(rail)}, []bool{true, true, true}},
		"one coffee is there, two are in the file": {file, []repository.KnownBill{same(coffee)}, []bool{true, false, false}},
		"a bill that was corrected since":          {file, []repository.KnownBill{{Now: version("Train", 28, "b"), First: rail}}, []bool{false, false, true}},
		"the same name for another amount":         {file, []repository.KnownBill{same(version("Coffee", 5, "a"))}, []bool{false, false, false}},
		"somebody else paid":                       {[]SplitwiseRow{row("Taxi", 10, 5)}, []repository.KnownBill{same(version("Taxi", 10, "b"))}, []bool{false}},
		"one bill took the name of another": {
			[]SplitwiseRow{row("Taxi", 10, 5), row("Coffee", 10, 5)},
			[]repository.KnownBill{{Now: version("Taxi", 10, "a"), First: version("Coffee", 10, "a")}, same(version("Taxi", 10, "a"))}, []bool{true, true},
		},
	} {
		if got := findRepeated(test.file, test.known, personIn(members, nil)); !slices.Equal(got, test.want) {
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
		"a card takes part of a forint": {"HUF", 100.5, 50.25, 50.25, nil, true},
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
