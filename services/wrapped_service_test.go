package services

import (
	"testing"
	"time"

	"unwise-backend/models"
)

func TestWrappedOffer(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	// Each bill is this many days ago, and was added the same day.
	bills := func(daysAgo ...int) (bills []models.Transaction) {
		for _, days := range daysAgo {
			day := now.AddDate(0, 0, -days)
			bills = append(bills, models.Transaction{Expense: models.Expense{Date: day.Format(time.DateOnly), CreatedAt: day}})
		}
		return bills
	}
	never := time.Time{}
	yesterday := now.AddDate(0, 0, -1)
	for name, tt := range map[string]struct {
		bills           []models.Transaction
		settled, isOver bool
		answeredAt      time.Time
		want            string
	}{
		"during the trip":                       {bills(4, 3, 2, 1, 0), false, false, never, ""},
		"settled during the trip":               {bills(4, 3, 2, 1, 0), true, false, never, ""},
		"quiet but owing":                       {bills(9, 8, 7, 6, 5), false, false, never, "ask"},
		"quiet and settled":                     {bills(9, 8, 7, 6, 5), true, false, never, "ready"},
		"not quiet for a group with long gaps":  {bills(16, 12, 11, 10, 7), false, false, never, ""},
		"someone said yes":                      {bills(9, 8, 7, 6, 5), false, true, yesterday, "ready"},
		"someone said not yet":                  {bills(9, 8, 7, 6, 5), false, false, yesterday, ""},
		"a bill was added after saying not yet": {bills(9, 8, 7, 6, 5), false, false, now.AddDate(0, 0, -8), "ask"},
		"long over":                             {bills(49, 48, 47, 46, 45), false, false, never, "ready"},
		"people who live together":              {bills(90, 70, 50, 45, 40), true, false, never, ""},
	} {
		if got := wrappedOffer(tt.bills, tt.settled, tt.isOver, tt.answeredAt, now); got != tt.want {
			t.Errorf("%s: got %q, want %q", name, got, tt.want)
		}
	}
}

func TestReceiptLinesAddUp(t *testing.T) {
	items := []models.ReceiptItem{{Name: "Crab", Price: 1200}, {Name: "Prawns", Price: 2180}}
	lines := receiptLines(items, 3549)
	if len(lines) != 3 || lines[0].Name != "Prawns" || lines[2] != (models.WrappedLine{Name: "Tax and extras", Amount: 169}) {
		t.Errorf("lines = %+v", lines)
	}
}
