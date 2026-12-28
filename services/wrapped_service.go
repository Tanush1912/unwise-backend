package services

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"
)

const (
	// minWrappedBills is how many bills it takes to have a story.
	minWrappedBills = 5
	// maxTripDays separates a trip from people who live together.
	maxTripDays = 21
	// minQuietDays is the shortest silence that can mean a trip is over.
	minQuietDays = 4
	// surelyOverDays is a silence so long that asking would be silly.
	surelyOverDays  = 30
	maxWrappedDays  = 8
	topWrappedDays  = 5
	maxReceiptRows  = 6
	shownStoryLasts = 14 * 24 * time.Hour
	// minNightQuietDays: nobody waits days to know that a night is over, but the first day of a trip looks the same.
	minNightQuietDays = 2
	// minMonths is from how many months on a story goes by month instead of by day.
	minMonths = 3
	// maxMonths is a year. Longer stories go by year, because they have two of the same month.
	maxMonths = 12
)

type WrappedService struct {
	expenseRepo repository.ExpenseRepository
	groupRepo   repository.GroupRepository
	rates       *RateService
}

func NewWrappedService(expenseRepo repository.ExpenseRepository, groupRepo repository.GroupRepository, rates *RateService) *WrappedService {
	return &WrappedService{expenseRepo: expenseRepo, groupRepo: groupRepo, rates: rates}
}

// GetOffer returns the story this group should be offered now, if any: one that a member showed
// to everyone, the story of a trip that has just ended, or that of the year for people who go on.
func (s *WrappedService) GetOffer(ctx context.Context, groupID, userID string) (*models.Wrapped, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	group, err := s.groupRepo.GetByID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group", err)
	}
	transactions, err := s.expenseRepo.GetTransactionsByGroupID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting transactions", err)
	}
	groupType := typeOf(group, billsBetween(transactions, "", ""))
	wrapped, err := s.offer(ctx, groupID, userID, groupType, transactions)
	if err != nil {
		return nil, err
	}
	if group.IsTypePicked || groupType != models.GroupTypeOther {
		wrapped.GroupType = groupType
	}
	return wrapped, nil
}

func (s *WrappedService) offer(ctx context.Context, groupID, userID string, groupType models.GroupType, transactions []models.Transaction) (*models.Wrapped, error) {
	from, to, shownAt, err := s.groupRepo.GetShownStory(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting shown story", err)
	}
	if time.Since(shownAt) < shownStoryLasts {
		wrapped, err := s.Get(ctx, groupID, userID, from, to)
		if err != nil {
			return nil, err
		}
		if wrapped.WrappedFacts != nil {
			wrapped.Offer, wrapped.OfferKey = "ready", shownAt.UTC().Format(time.RFC3339)
			return wrapped, nil
		}
	}

	if year := yearToTell(transactions, groupType, time.Now()); year != "" {
		wrapped, err := s.Get(ctx, groupID, userID, year+"-01-01", year+"-12-31")
		if err != nil {
			return nil, err
		}
		if wrapped.WrappedFacts != nil {
			wrapped.Offer, wrapped.OfferKey = "ready", year
			return wrapped, nil
		}
	}

	wrapped, err := s.Get(ctx, groupID, userID, "", "")
	if err != nil || wrapped.WrappedFacts == nil {
		return wrapped, err
	}
	couples, err := loadCouples(ctx, s.groupRepo, groupID)
	if err != nil {
		return nil, err
	}
	isOver, answeredAt, err := s.groupRepo.GetTripAnswer(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting trip answer", err)
	}
	wrapped.Offer, wrapped.OfferKey = wrappedOffer(billsBetween(transactions, "", ""), groupType, isSettled(transactions, couples), isOver, answeredAt, time.Now()), wrapped.To
	return wrapped, nil
}

// Show offers the story of these dates to everyone in the group.
func (s *WrappedService) Show(ctx context.Context, groupID, userID, from, to string) error {
	wrapped, err := s.Get(ctx, groupID, userID, from, to)
	if err != nil {
		return err
	}
	if wrapped.WrappedFacts == nil {
		return apperrors.InvalidRequest("There are too few bills in these dates.")
	}
	if err := s.groupRepo.ShowStory(ctx, groupID, from, to); err != nil {
		return apperrors.DatabaseError("showing story", err)
	}
	return nil
}

func billsBetween(transactions []models.Transaction, from, to string) []models.Transaction {
	bills := []models.Transaction{}
	for _, t := range transactions {
		if t.Category == models.TransactionCategoryExpense && t.TotalAmount > 0 && (from == "" || t.Date >= from) && (to == "" || t.Date <= to) {
			bills = append(bills, t)
		}
	}
	return bills
}

// Get tells the story between two dates, or of everything when they are empty.
func (s *WrappedService) Get(ctx context.Context, groupID, userID, from, to string) (*models.Wrapped, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	for _, date := range []string{from, to} {
		if _, err := time.Parse(time.DateOnly, date); date != "" && err != nil {
			return nil, apperrors.InvalidRequest("Dates look like 2026-12-31.")
		}
	}
	group, err := s.groupRepo.GetByID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group", err)
	}
	transactions, err := s.expenseRepo.GetTransactionsByGroupID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting transactions", err)
	}

	bills := billsBetween(transactions, from, to)
	wrapped := &models.Wrapped{Bills: len(bills)}
	if len(bills) < minWrappedBills {
		return wrapped, nil
	}

	currency := bills[0].Currency
	convert := func(amount float64, _ string) (float64, error) { return amount, nil }
	isMixed := slices.ContainsFunc(bills, func(b models.Transaction) bool { return b.Currency != currency })
	if isMixed {
		currency = group.DefaultCurrency
		if convert, err = s.rates.Converter(ctx, currency); err != nil {
			return nil, apperrors.ExchangeRatesUnavailable(err)
		}
	}
	members := make(map[string]bool)
	for _, member := range group.Members {
		members[member.ID] = true
	}
	facts, biggestID, err := wrappedFacts(bills, members, convert)
	if err != nil {
		return nil, apperrors.ExchangeRatesUnavailable(err)
	}
	facts.Currency, facts.IsEstimate = currency, isMixed
	// With two currencies the lines would not add up to the total.
	if night := oneNight(bills); night != nil && !isMixed {
		facts.Night = nightLines(night)
	}

	items, err := s.expenseRepo.GetReceiptItems(ctx, biggestID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting receipt items", err)
	}
	if len(items) > 0 {
		facts.Biggest.Lines = receiptLines(items, facts.Biggest.Amount)
	}
	wrapped.WrappedFacts = facts
	return wrapped, nil
}

// AnswerTrip records whether the trip is over, for everyone in the group.
func (s *WrappedService) AnswerTrip(ctx context.Context, groupID, userID string, isOver bool) error {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return err
	}
	if err := s.groupRepo.SetTripAnswer(ctx, groupID, isOver); err != nil {
		return apperrors.DatabaseError("setting trip answer", err)
	}
	return nil
}

func isSettled(transactions []models.Transaction, couples couples) bool {
	balances := make(map[[2]string]float64)
	for _, t := range transactions {
		for _, payer := range t.Payers {
			balances[[2]string{couples.standIn(payer.UserID, ""), t.Currency}] += payer.AmountPaid
		}
		for _, split := range t.Splits {
			balances[[2]string{couples.standIn(split.UserID, ""), t.Currency}] -= split.Amount
		}
	}
	for _, balance := range balances {
		if math.Abs(balance) >= BalanceThreshold {
			return false
		}
	}
	return true
}

func daysBetween(from, to string) int {
	a, _ := time.Parse(time.DateOnly, from)
	b, _ := time.Parse(time.DateOnly, to)
	return int(math.Round(b.Sub(a).Hours() / 24))
}

// yearToTell is the year that people who go on, like in a flat, can look back on now: around New Year, when they
// had bills in enough of its months.
func yearToTell(transactions []models.Transaction, groupType models.GroupType, now time.Time) string {
	year := now.Year()
	switch {
	case now.Month() == time.January && now.Day() <= 20:
		year--
	case now.Month() != time.December || now.Day() < 27:
		return ""
	}
	name := strconv.Itoa(year)
	months := map[string]bool{}
	for _, bill := range billsBetween(transactions, name+"-01-01", name+"-12-31") {
		months[bill.Date[:len("2026-01")]] = true
	}
	if groupType == models.GroupTypeTrip || len(months) < minMonths {
		return ""
	}
	return name
}

func monthsBetween(from, to string) int {
	a, _ := time.Parse("2006-01", from)
	b, _ := time.Parse("2006-01", to)
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}

// wrappedOffer guesses whether a trip has ended from how the group spends. A trip is one short burst of bills
// followed by a silence that is long compared to the group's own rhythm. Only when someone said that it is a trip
// can it be a long one, and a home is never over.
func wrappedOffer(bills []models.Transaction, groupType models.GroupType, settled, isOver bool, answeredAt, now time.Time) string {
	dates := []string{}
	lastAdded := time.Time{}
	for _, bill := range bills {
		dates = append(dates, bill.Date)
		if bill.CreatedAt.After(lastAdded) {
			lastAdded = bill.CreatedAt
		}
	}
	slices.Sort(dates)
	first, last := dates[0], dates[len(dates)-1]
	if groupType == models.GroupTypeHome || (daysBetween(first, last)+1 > maxTripDays && groupType != models.GroupTypeTrip) {
		return ""
	}
	longestGap := 0
	for i := 1; i < len(dates); i++ {
		longestGap = max(longestGap, daysBetween(dates[i-1], dates[i]))
	}
	minQuiet := max(minQuietDays, 3*longestGap)
	if groupType != models.GroupTypeTrip && oneNight(bills) != nil {
		// Midnight is no gap.
		minQuiet = minNightQuietDays
	}
	// Bills are often typed in later, so adding one breaks the silence too.
	today := now.Format(time.DateOnly)
	quiet := min(daysBetween(last, today), daysBetween(lastAdded.Format(time.DateOnly), today))
	hasAnswer := answeredAt.After(lastAdded)

	switch {
	case hasAnswer && isOver:
		return "ready"
	case quiet < minQuiet:
		return ""
	case settled || quiet >= surelyOverDays:
		return "ready"
	case hasAnswer:
		return ""
	}
	return "ask"
}

// wrappedFacts only states what the bills show. It also returns the biggest bill's ID.
func wrappedFacts(bills []models.Transaction, members map[string]bool, convert func(float64, string) (float64, error)) (*models.WrappedFacts, string, error) {
	facts := &models.WrappedFacts{From: bills[0].Date, To: bills[0].Date, Payers: []models.WrappedPerson{}}
	months, monthsOf := map[string]bool{}, map[string]map[string]bool{}
	nameOf := func(bill models.Transaction) string { return strings.ToLower(strings.TrimSpace(bill.Description)) }
	for _, bill := range bills {
		month, name := bill.Date[:len("2026-01")], nameOf(bill)
		if months[month] = true; monthsOf[name] == nil {
			monthsOf[name] = map[string]bool{}
		}
		monthsOf[name][month] = true
	}
	isLong := len(months) >= minMonths
	unit := len("2026-01")
	dates := slices.Sorted(maps.Keys(months))
	if first, last := dates[0], dates[len(dates)-1]; monthsBetween(first, last) >= maxMonths {
		unit = len("2026")
	}
	// The rent is the biggest bill of every month, so there is nothing to say about it.
	isUsual := func(bill models.Transaction) bool { return isLong && len(monthsOf[nameOf(bill)]) >= minMonths }
	isAllUsual := !slices.ContainsFunc(bills, func(bill models.Transaction) bool { return !isUsual(bill) })
	perDay, paid, joined, people := map[string]float64{}, map[string]int{}, map[string]int{}, map[string]bool{}
	var biggest *models.Transaction
	most := 0.0
	for i, bill := range bills {
		amount, err := convert(bill.TotalAmount, bill.Currency)
		if err != nil {
			return nil, "", err
		}
		facts.From, facts.To = min(facts.From, bill.Date), max(facts.To, bill.Date)
		facts.Total += amount
		if isLong {
			perDay[bill.Date[:unit]] += amount
		} else {
			perDay[bill.Date] += amount
		}
		if amount > most && (isAllUsual || !isUsual(bill)) {
			biggest, most = &bills[i], amount
		}
		// Someone can be listed twice after claiming a guest's place.
		payers, sharers := map[string]bool{}, map[string]bool{}
		for _, payer := range bill.Payers {
			if payer.AmountPaid > 0 {
				payers[payer.UserID] = true
			}
		}
		for _, split := range bill.Splits {
			if split.Amount > 0 {
				sharers[split.UserID], people[split.UserID] = true, true
			}
		}
		for id := range payers {
			paid[id]++
		}
		for id := range sharers {
			joined[id]++
		}
	}
	facts.Total = math.Round(facts.Total*RoundingFactor) / RoundingFactor
	facts.People = len(people)

	for _, date := range slices.Sorted(maps.Keys(perDay)) {
		facts.Days = append(facts.Days, models.WrappedDay{Date: date, Amount: math.Round(perDay[date]*RoundingFactor) / RoundingFactor})
	}
	if worst, _, ok := winner(perDay, 0.01); ok && len(perDay) > 1 {
		facts.WorstDay = worst
	}
	mostDays := topWrappedDays
	if isLong {
		mostDays = maxMonths
	}
	if daysBetween(facts.From, facts.To)+1 > maxWrappedDays && len(facts.Days) > mostDays {
		byAmount := slices.SortedFunc(slices.Values(facts.Days), func(a, b models.WrappedDay) int { return cmp.Compare(b.Amount, a.Amount) })
		facts.Days = slices.SortedFunc(slices.Values(byAmount[:mostDays]), func(a, b models.WrappedDay) int { return cmp.Compare(a.Date, b.Date) })
	}

	paidScores, freeScores := map[string]float64{}, map[string]float64{}
	for id := range members {
		if paid[id] > 0 || joined[id] > 0 {
			facts.Payers = append(facts.Payers, models.WrappedPerson{UserID: id, Bills: paid[id]})
			paidScores[id] = float64(paid[id])
		}
		if paid[id] == 0 && joined[id] > 0 {
			freeScores[id] = float64(joined[id])
		}
	}
	slices.SortFunc(facts.Payers, func(a, b models.WrappedPerson) int {
		return cmp.Or(cmp.Compare(b.Bills, a.Bills), cmp.Compare(a.UserID, b.UserID))
	})
	if id, _, ok := winner(paidScores, 2); ok && len(facts.Payers) > 1 {
		facts.TopPayer = id
	}
	if id, n, ok := winner(freeScores, 3); ok {
		facts.NeverPaid = &models.WrappedPerson{UserID: id, Bills: int(n)}
	}

	facts.Biggest = models.WrappedBill{
		Description: biggest.Description, Date: biggest.Date, Amount: biggest.TotalAmount, Currency: biggest.Currency, Lines: []models.WrappedLine{},
	}
	splits := slices.SortedFunc(slices.Values(biggest.Splits), func(a, b models.ExpenseSplit) int { return cmp.Compare(b.Amount, a.Amount) })
	rest := 0.0
	for _, split := range splits {
		if split.Amount <= 0 {
			continue
		}
		if len(facts.Biggest.Lines) < maxReceiptRows-1 || len(splits) <= maxReceiptRows {
			facts.Biggest.Lines = append(facts.Biggest.Lines, models.WrappedLine{UserID: split.UserID, Amount: split.Amount})
		} else {
			rest += split.Amount
		}
	}
	if rest > 0 {
		facts.Biggest.Lines = append(facts.Biggest.Lines, models.WrappedLine{Name: "Everyone else", Amount: math.Round(rest*RoundingFactor) / RoundingFactor})
	}
	return facts, biggest.ID, nil
}

// receiptLines keeps the most expensive items. The rest, with tax and tips, becomes one line, so
// the receipt still adds up.
func receiptLines(items []models.ReceiptItem, total float64) []models.WrappedLine {
	sorted := slices.SortedFunc(slices.Values(items), func(a, b models.ReceiptItem) int { return cmp.Compare(b.Price, a.Price) })
	lines, sum := []models.WrappedLine{}, 0.0
	for _, item := range sorted[:min(len(sorted), maxReceiptRows-1)] {
		lines = append(lines, models.WrappedLine{Name: item.Name, Amount: item.Price})
		sum += item.Price
	}
	if rest := math.Round((total-sum)*RoundingFactor) / RoundingFactor; rest != 0 {
		name := "Tax and extras"
		if len(sorted) > len(lines) {
			name = "Everything else"
		} else if rest < 0 {
			name = "Discount"
		}
		lines = append(lines, models.WrappedLine{Name: name, Amount: rest})
	}
	return lines
}
