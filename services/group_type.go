package services

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"time"

	"unwise-backend/models"
)

var (
	// Taxis and petrol say nothing: people who live together pay for those too.
	tripBill = regexp.MustCompile(`(?i)\b(flights?|airport|visa|luggage|ferry|safari|sightseeing)\b`)
	tripName = regexp.MustCompile(`(?i)\b(trip|vacation|holidays?|weekend|getaway|tour|roadtrip|honeymoon)\b`)
	homeName = regexp.MustCompile(`(?i)\b(flat|apartment|flatmates|roommates|roomies|hostel|pg)\b`)
)

// typeOf is what someone picked for the group, or else what its bills look like. "Other" means that they do not say.
// It only decides how things are told, never an amount.
func typeOf(group *models.Group, bills []models.Transaction) models.GroupType {
	if group.IsTypePicked {
		return group.Type
	}
	home, trip, isAbroad := 0, 0, false
	for _, bill := range bills {
		switch category := knownCategory(models.UncategorisedBill{Description: bill.Description}); {
		case category == "home":
			home++
		case category == "stay" || tripBill.MatchString(bill.Description):
			trip++
		}
		isAbroad = isAbroad || bill.Currency != group.DefaultCurrency
	}
	if isAbroad {
		trip++
	}
	switch {
	case home > trip:
		return models.GroupTypeHome
	case trip > home:
		return models.GroupTypeTrip
	case tripName.MatchString(group.Name):
		return models.GroupTypeTrip
	case homeName.MatchString(group.Name):
		return models.GroupTypeHome
	}
	return models.GroupTypeOther
}

const (
	// longestNight is from the first drink to the last taxi.
	longestNight = 14 * time.Hour
	// shortestNight leaves out bills that were all typed in at once, whose times mean nothing.
	shortestNight = time.Hour
	fewestTimes   = 3
	maxNightRows  = 7
)

// oneNight returns the bills in order when they are all from one evening, or one day out, and it is known when
// each of them was.
func oneNight(bills []models.Transaction) []models.Transaction {
	type timed struct {
		at   time.Time
		bill models.Transaction
	}
	list, times := []timed{}, map[time.Time]bool{}
	for _, bill := range bills {
		if len(bill.Time) < len("15:04") {
			return nil
		}
		at, err := time.Parse(time.DateOnly+" 15:04", bill.Date+" "+bill.Time[:len("15:04")])
		if err != nil {
			return nil
		}
		list, times[at] = append(list, timed{at, bill}), true
	}
	if len(times) < fewestTimes {
		return nil
	}
	slices.SortStableFunc(list, func(a, b timed) int { return a.at.Compare(b.at) })
	first, last := list[0].at, list[len(list)-1].at
	if long := last.Sub(first); long < shortestNight || long > longestNight {
		return nil
	}
	// Dinner and then breakfast are two days, however close they are.
	if first.Day() != last.Day() && (first.Hour() < 15 || last.Hour() > 6) {
		return nil
	}
	night := make([]models.Transaction, len(list))
	for i := range list {
		night[i] = list[i].bill
	}
	return night
}

// nightLines is the receipt of a whole night. With a lot of bills it keeps the biggest, and still adds up.
func nightLines(night []models.Transaction) []models.WrappedLine {
	least := 0.0
	if len(night) > maxNightRows {
		amounts := []float64{}
		for _, bill := range night {
			amounts = append(amounts, bill.TotalAmount)
		}
		slices.SortFunc(amounts, func(a, b float64) int { return cmp.Compare(b, a) })
		least = amounts[maxNightRows-2]
	}
	lines, rest := []models.WrappedLine{}, 0.0
	for _, bill := range night {
		if bill.TotalAmount < least || (least > 0 && len(lines) == maxNightRows-1) {
			rest += bill.TotalAmount
			continue
		}
		lines = append(lines, models.WrappedLine{Time: bill.Time[:len("15:04")], Name: bill.Description, Amount: bill.TotalAmount})
	}
	if rest > 0 {
		lines = append(lines, models.WrappedLine{Name: "Everything else", Amount: math.Round(rest*RoundingFactor) / RoundingFactor})
	}
	return lines
}
