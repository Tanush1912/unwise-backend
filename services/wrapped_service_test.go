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
		if got := wrappedOffer(tt.bills, models.GroupTypeOther, tt.settled, tt.isOver, tt.answeredAt, now); got != tt.want {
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

func TestGroupType(t *testing.T) {
	bills := func(names ...string) (bills []models.Transaction) {
		for _, name := range names {
			bills = append(bills, models.Transaction{Expense: models.Expense{Description: name, Currency: "INR", Date: "2026-12-01"}})
		}
		return bills
	}
	abroad := bills("Dinner")
	abroad[0].Currency = "THB"
	for name, tt := range map[string]struct {
		group models.Group
		bills []models.Transaction
		want  models.GroupType
	}{
		"rent and wifi":                   {models.Group{Name: "Gang"}, bills("December rent", "Wifi", "Dinner"), models.GroupTypeHome},
		"a hotel":                         {models.Group{Name: "Gang"}, bills("Hotel Taj", "Dinner"), models.GroupTypeTrip},
		"a rented bike is not a rent":     {models.Group{Name: "Gang"}, bills("Bike rent", "Rent a scooter", "Villa"), models.GroupTypeTrip},
		"another currency":                {models.Group{Name: "Gang"}, abroad, models.GroupTypeTrip},
		"only its name says something":    {models.Group{Name: "Lisbon weekend"}, bills("Dinner"), models.GroupTypeTrip},
		"bills say more than the name":    {models.Group{Name: "Weekend"}, bills("Rent", "Maid"), models.GroupTypeHome},
		"nothing says anything":           {models.Group{Name: "Gang"}, bills("Dinner", "Taxi"), models.GroupTypeOther},
		"what someone picked always wins": {models.Group{Name: "Goa trip", Type: models.GroupTypeCouple, IsTypePicked: true}, bills("Hotel"), models.GroupTypeCouple},
	} {
		tt.group.DefaultCurrency = "INR"
		if got := typeOf(&tt.group, tt.bills); got != tt.want {
			t.Errorf("%s: got %s, want %s", name, got, tt.want)
		}
	}
}

func TestOneNight(t *testing.T) {
	at := func(times ...string) (bills []models.Transaction) {
		for i, day := range times {
			bills = append(bills, models.Transaction{Expense: models.Expense{Date: day[:10], Time: day[11:] + ":00", TotalAmount: float64(100 + i), Description: "x", ID: day}})
		}
		return bills
	}
	for name, tt := range map[string]struct {
		bills []models.Transaction
		want  bool
	}{
		"past midnight":         {at("2026-12-05 23:40", "2026-12-05 19:10", "2026-12-06 01:20"), true},
		"a day out":             {at("2026-12-05 10:00", "2026-12-05 13:10", "2026-12-05 21:20"), true},
		"typed in at once":      {at("2026-12-05 16:55", "2026-12-05 16:56", "2026-12-05 16:57"), false},
		"no times":              {at("2026-12-05 12:00", "2026-12-05 12:00", "2026-12-05 12:00"), false},
		"dinner then breakfast": {at("2026-12-05 20:00", "2026-12-05 21:00", "2026-12-06 09:00"), false},
	} {
		if got := oneNight(tt.bills) != nil; got != tt.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	night := oneNight(at("2026-12-05 18:00", "2026-12-05 19:00", "2026-12-05 20:00", "2026-12-05 21:00", "2026-12-05 22:00", "2026-12-05 23:00", "2026-12-06 00:10", "2026-12-06 01:10", "2026-12-06 02:10"))
	lines, sum := nightLines(night), 0.0
	for _, line := range lines {
		sum += line.Amount
	}
	if len(lines) != maxNightRows || sum != 936 {
		t.Errorf("%d lines, %v in total", len(lines), sum)
	}
	same := oneNight(at("2026-12-05 18:00", "2026-12-05 19:00", "2026-12-05 20:00", "2026-12-05 21:00", "2026-12-05 22:00", "2026-12-05 23:00", "2026-12-06 00:10", "2026-12-06 01:10"))
	for i := range same {
		same[i].TotalAmount = 10
	}
	same[6].TotalAmount = 100
	if lines = nightLines(same); lines[5].Amount != 100 || lines[6].Amount != 20 {
		t.Errorf("the biggest bill is missing: %+v", lines)
	}
}

func TestWhenItIsOffered(t *testing.T) {
	month := func(date string) models.Transaction {
		return models.Transaction{Expense: models.Expense{Date: date, TotalAmount: 5, Category: models.TransactionCategoryExpense}}
	}
	year := []models.Transaction{month("2026-03-01"), month("2026-06-01"), month("2026-09-01")}
	for date, want := range map[string]string{"2026-12-28": "2026", "2027-01-10": "2026", "2026-11-01": "", "2027-02-01": ""} {
		now, _ := time.Parse(time.DateOnly, date)
		if got := yearToTell(year, models.GroupTypeHome, now); got != want {
			t.Errorf("%s: got %q", date, got)
		}
		if yearToTell(year, models.GroupTypeTrip, now) != "" {
			t.Errorf("%s: a trip has no year", date)
		}
	}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ago := func(days int, clock string) models.Transaction {
		day := now.AddDate(0, 0, -days)
		return models.Transaction{Expense: models.Expense{Date: day.Format(time.DateOnly), Time: clock, CreatedAt: day}}
	}
	flat := []models.Transaction{ago(9, "12:00"), ago(7, "12:00"), ago(6, "12:00")}
	long := []models.Transaction{ago(60, "12:00"), ago(40, "12:00"), ago(32, "12:00")}
	night := []models.Transaction{ago(3, "19:00"), ago(3, "20:30"), ago(2, "01:00")}
	for name, got := range map[string]bool{
		"a home is never over":           wrappedOffer(flat, models.GroupTypeHome, false, false, time.Time{}, now) == "",
		"a long trip can be":             wrappedOffer(long, models.GroupTypeTrip, false, true, now, now) == "ready",
		"a night is, soon":               wrappedOffer(night, models.GroupTypeOther, true, false, time.Time{}, now) == "ready",
		"the first day of a trip is not": wrappedOffer(night, models.GroupTypeTrip, true, false, time.Time{}, now) == "",
	} {
		if !got {
			t.Error(name)
		}
	}
}

func TestLongStoriesAddUp(t *testing.T) {
	for months, want := range map[int]string{12: "2025-01", 13: "2025"} {
		bills, total := []models.Transaction{}, 0.0
		for i := range months {
			amount := float64(i + 1)
			total += amount
			day := time.Date(2025, time.Month(i+1), 5, 0, 0, 0, 0, time.UTC)
			bills = append(bills, models.Transaction{Expense: models.Expense{Date: day.Format(time.DateOnly), TotalAmount: amount, Currency: "INR"}})
		}
		facts, _, err := wrappedFacts(bills, nil, func(amount float64, _ string) (float64, error) { return amount, nil })
		if err != nil {
			t.Fatal(err)
		}
		sum := 0.0
		for _, day := range facts.Days {
			sum += day.Amount
		}
		if facts.Days[0].Date != want || sum != total || facts.Total != total {
			t.Errorf("%d months: %+v, total %v", months, facts.Days, facts.Total)
		}
	}
}
