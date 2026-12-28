package services

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type ImportService interface {
	PreviewSplitwiseCSV(ctx context.Context, groupID, userID string, file io.Reader) (*SplitwisePreviewResult, error)
	ImportSplitwiseCSV(ctx context.Context, groupID, userID string, file io.Reader, memberMapping map[string]*string, keepRepeated bool) (*SplitwiseImportResult, error)
}

type importService struct {
	groupRepo   repository.GroupRepository
	userRepo    repository.UserRepository
	expenseRepo repository.ExpenseRepository
	db          *database.DB
}

func NewImportService(
	groupRepo repository.GroupRepository,
	userRepo repository.UserRepository,
	expenseRepo repository.ExpenseRepository,
	db *database.DB,
) ImportService {
	return &importService{
		groupRepo:   groupRepo,
		userRepo:    userRepo,
		expenseRepo: expenseRepo,
		db:          db,
	}
}

func (s *importService) requireMembership(ctx context.Context, groupID, userID string) error {
	return RequireGroupMembership(ctx, s.groupRepo, groupID, userID)
}

type SplitwisePreviewResult struct {
	CSVMembers        []string                `json:"csv_members"`
	GroupMembers      []models.User           `json:"group_members"`
	SuggestedMappings map[string]*string      `json:"suggested_mappings"`
	ExpenseCount      int                     `json:"expense_count"`
	PaymentCount      int                     `json:"payment_count"`
	Totals            []models.CurrencyAmount `json:"totals"`
	// Repeated are the rows that the group seems to have already.
	Repeated []RepeatedRow `json:"repeated"`
}

type SplitwiseImportResult struct {
	Success          bool `json:"success"`
	ImportedExpenses int  `json:"imported_expenses"`
	ImportedPayments int  `json:"imported_payments"`
	// Repeated is how many rows were left out because the group has them already.
	Repeated            int      `json:"repeated"`
	CreatedPlaceholders []string `json:"created_placeholders"`
	Errors              []string `json:"errors,omitempty"`
}

type RepeatedRow struct {
	Date        string  `json:"date"`
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"`
}

type SplitwiseRow struct {
	Date        time.Time
	Description string
	Category    string
	Cost        float64
	Currency    string
	Balances    map[string]float64
}

const (
	fixedColumnCount = 5
)

func (r SplitwiseRow) isPayment() bool { return strings.EqualFold(r.Category, "payment") }

// billKey is the same for a row and for the bill it became. It includes who is better or worse off by how
// much: two people can both have paid a taxi of the same price on the same day.
func billKey(date, description string, amount float64, currency string, isPayment bool, nets map[string]int) string {
	key := fmt.Sprintf("%s|%s|%.2f|%s|%t", date, strings.ToLower(strings.Join(strings.Fields(description), " ")), amount, currency, isPayment)
	for _, id := range slices.Sorted(maps.Keys(nets)) {
		if nets[id] != 0 {
			key += fmt.Sprintf("|%s %d", id, nets[id])
		}
	}
	return key
}

func toCents(amount float64) int { return int(math.Round(amount * RoundingFactor)) }

func netsOf(payers, splits []models.VersionShare) map[string]int {
	nets := map[string]int{}
	for _, p := range payers {
		nets[p.UserID] += toCents(p.Amount)
	}
	for _, s := range splits {
		nets[s.UserID] -= toCents(s.Amount)
	}
	return nets
}

// findRepeated marks the rows that are in the group already. Each bill there stands for one row, so two
// equal coffees in a file are both new the first time, and both repeated the second time. A bill that was
// corrected since is still known by what it was when it was added.
func findRepeated(rows []SplitwiseRow, known []repository.KnownBill, idOf func(name string) string) []bool {
	bills := map[string][]int{}
	for i, bill := range known {
		now := billKey(bill.Now.Date, bill.Now.Description, bill.Now.Amount, bill.Now.Currency, bill.IsPayment, netsOf(bill.Now.Payers, bill.Now.Splits))
		bills[now] = append(bills[now], i)
		if first := billKey(bill.First.Date, bill.First.Description, bill.First.Amount, bill.First.Currency, bill.IsPayment, netsOf(bill.First.Payers, bill.First.Splits)); first != now {
			bills[first] = append(bills[first], i)
		}
	}
	keys := make([]string, len(rows))
	for i, row := range rows {
		nets := map[string]int{}
		for name, balance := range row.Balances {
			nets[idOf(name)] += toCents(balance)
		}
		keys[i] = billKey(row.Date.Format(time.DateOnly), row.Description, row.Cost, row.Currency, row.isPayment(), nets)
	}
	// A bill can fit two rows, by what it is and by what it was. Whoever has it already then looks for
	// another one, so that as many rows as possible find theirs.
	rowOf := map[int]int{}
	var find func(row int, seen map[int]bool) bool
	find = func(row int, seen map[int]bool) bool {
		for _, bill := range bills[keys[row]] {
			if seen[bill] {
				continue
			}
			seen[bill] = true
			if other, isTaken := rowOf[bill]; !isTaken || find(other, seen) {
				rowOf[bill] = row
				return true
			}
		}
		return false
	}
	for i := range rows {
		find(i, map[int]bool{})
	}
	repeated := make([]bool, len(rows))
	for _, row := range rowOf {
		repeated[row] = true
	}
	return repeated
}

// personIn finds out who a name in the file is: whoever it was matched to, or else whoever has that name.
func personIn(members []models.User, mapping map[string]*string) func(name string) string {
	return func(name string) string {
		if id := mapping[name]; id != nil && *id != "" {
			return *id
		}
		for _, m := range members {
			if strings.EqualFold(strings.TrimSpace(m.Name), name) {
				return m.ID
			}
		}
		return "new " + name
	}
}

func (s *importService) PreviewSplitwiseCSV(ctx context.Context, groupID, userID string, file io.Reader) (*SplitwisePreviewResult, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	group, err := s.groupRepo.GetByID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group for currency", err)
	}

	reader := csv.NewReader(file)

	header, err := reader.Read()
	if err != nil {
		return nil, apperrors.InvalidRequest("Failed to read CSV header: " + err.Error())
	}

	if len(header) < fixedColumnCount+1 {
		return nil, apperrors.InvalidRequest("CSV must have at least 6 columns (Date, Description, Category, Cost, Currency, and at least one member)")
	}

	csvMembers := header[fixedColumnCount:]

	for i, name := range csvMembers {
		csvMembers[i] = strings.TrimSpace(name)
	}

	expenseCount := 0
	paymentCount := 0
	totals := make(map[string]float64)
	var rows []SplitwiseRow

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}

		if len(row) < fixedColumnCount || strings.TrimSpace(row[0]) == "" {
			continue
		}

		if strings.Contains(strings.ToLower(row[1]), "total balance") {
			continue
		}

		if parsed, err := s.parseSplitwiseRow(row, csvMembers, group.DefaultCurrency); err == nil {
			rows = append(rows, *parsed)
		}
		category := strings.TrimSpace(row[2])
		cost, _ := strconv.ParseFloat(strings.TrimSpace(row[3]), 64)

		if strings.ToLower(category) == "payment" {
			paymentCount++
		} else {
			expenseCount++
			totals[cmp.Or(normalizeCurrency(row[4]), group.DefaultCurrency)] += cost
		}
	}

	groupMembers, err := s.groupRepo.GetMembers(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group members", err)
	}

	suggestedMappings := make(map[string]*string)
	for _, csvMember := range csvMembers {
		suggestedMappings[csvMember] = nil

		csvNameLower := strings.ToLower(strings.TrimSpace(csvMember))
		for _, gm := range groupMembers {
			gmNameLower := strings.ToLower(strings.TrimSpace(gm.Name))
			if csvNameLower == gmNameLower {
				id := gm.ID
				suggestedMappings[csvMember] = &id
				break
			}
		}
	}

	known, err := s.expenseRepo.KnownBills(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting bills", err)
	}
	repeated := []RepeatedRow{}
	for i, isRepeated := range findRepeated(rows, known, personIn(groupMembers, suggestedMappings)) {
		if isRepeated {
			repeated = append(repeated, RepeatedRow{Date: rows[i].Date.Format(time.DateOnly), Description: rows[i].Description, Amount: rows[i].Cost, Currency: rows[i].Currency})
		}
	}

	currencyTotals := make([]models.CurrencyAmount, 0, len(totals))
	for currency, amount := range totals {
		currencyTotals = append(currencyTotals, models.CurrencyAmount{Currency: currency, Amount: amount})
	}

	return &SplitwisePreviewResult{
		CSVMembers:        csvMembers,
		GroupMembers:      groupMembers,
		SuggestedMappings: suggestedMappings,
		ExpenseCount:      expenseCount,
		PaymentCount:      paymentCount,
		Totals:            currencyTotals,
		Repeated:          repeated,
	}, nil
}

func (s *importService) ImportSplitwiseCSV(ctx context.Context, groupID, userID string, file io.Reader, memberMapping map[string]*string, keepRepeated bool) (*SplitwiseImportResult, error) {
	zap.L().Info("Starting Splitwise CSV import",
		zap.String("group_id", groupID),
		zap.String("user_id", userID),
		zap.Int("mapping_count", len(memberMapping)))

	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	group, err := s.groupRepo.GetByID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group for currency", err)
	}

	reader := csv.NewReader(file)

	header, err := reader.Read()
	if err != nil {
		return nil, apperrors.InvalidRequest("Failed to read CSV header: " + err.Error())
	}

	if len(header) < fixedColumnCount+1 {
		return nil, apperrors.InvalidRequest("CSV must have at least 6 columns")
	}

	csvMembers := header[fixedColumnCount:]
	for i, name := range csvMembers {
		csvMembers[i] = strings.TrimSpace(name)
	}
	if err := checkMapping(csvMembers, memberMapping, group.Members); err != nil {
		return nil, err
	}

	result := &SplitwiseImportResult{
		Success:             true,
		CreatedPlaceholders: []string{},
		Errors:              []string{},
	}

	var rows []SplitwiseRow
	rowNum := 1
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		rowNum++
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("Row %d: Failed to parse - %v", rowNum, err))
			continue
		}

		row, err := s.parseSplitwiseRow(record, csvMembers, group.DefaultCurrency)
		if err != nil {
			if err.Error() != "skip" {
				result.Errors = append(result.Errors, fmt.Sprintf("Row %d: %v", rowNum, err))
			}
			continue
		}

		rows = append(rows, *row)
	}

	err = s.db.WithTx(ctx, func(q database.Querier) error {
		txGroupRepo := s.groupRepo.WithTx(q)
		txUserRepo := s.userRepo.WithTx(q)
		txExpenseRepo := s.expenseRepo.WithTx(q)
		// Checked again under the lock: someone can have joined as one of these guests.
		if err := txGroupRepo.Lock(ctx, groupID); err != nil {
			return fmt.Errorf("locking group: %w", err)
		}
		members, err := txGroupRepo.GetMembers(ctx, groupID)
		if err != nil {
			return fmt.Errorf("getting members: %w", err)
		}
		if err := checkMapping(csvMembers, memberMapping, members); err != nil {
			return err
		}
		// Under the lock, so that sending the same file twice at once adds it once.
		repeated := make([]bool, len(rows))
		if !keepRepeated {
			known, err := txExpenseRepo.KnownBills(ctx, groupID)
			if err != nil {
				return fmt.Errorf("getting bills: %w", err)
			}
			repeated = findRepeated(rows, known, personIn(members, memberMapping))
		}
		// Nobody needs a guest whose bills are all left out.
		isNeeded := func(name string) bool { return !slices.Contains(repeated, true) || hasNewRow(rows, repeated, name) }
		resolvedMapping := make(map[string]string)

		for csvMember, userIDPtr := range memberMapping {
			if userIDPtr != nil && *userIDPtr != "" {
				resolvedMapping[csvMember] = *userIDPtr
			} else if isNeeded(csvMember) {
				placeholder := &models.User{
					ID:            uuid.New().String(),
					Name:          csvMember,
					IsPlaceholder: true,
				}
				if err := txUserRepo.Create(ctx, placeholder); err != nil {
					return fmt.Errorf("creating placeholder for '%s': %w", csvMember, err)
				}

				if err := txGroupRepo.AddMember(ctx, groupID, placeholder.ID); err != nil {
					return fmt.Errorf("adding placeholder '%s' to group: %w", csvMember, err)
				}

				resolvedMapping[csvMember] = placeholder.ID
				result.CreatedPlaceholders = append(result.CreatedPlaceholders, csvMember)
				zap.L().Info("Created placeholder user", zap.String("name", csvMember), zap.String("id", placeholder.ID))
			}
		}

		for i, row := range rows {
			if repeated[i] {
				result.Repeated++
				continue
			}
			if row.isPayment() {
				err := s.importPaymentRow(ctx, txExpenseRepo, groupID, userID, row, resolvedMapping)
				if err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("Row %d: %v", i+2, err))
					continue
				}
				result.ImportedPayments++
			} else {
				err := s.importExpenseRow(ctx, txExpenseRepo, groupID, userID, row, resolvedMapping)
				if err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("Row %d: %v", i+2, err))
					continue
				}
				result.ImportedExpenses++
			}
		}

		return nil
	})

	if err != nil {
		zap.L().Error("Failed to import Splitwise CSV", zap.Error(err))
		if appErr := (*apperrors.AppError)(nil); errors.As(err, &appErr) {
			return nil, appErr
		}
		return nil, apperrors.DatabaseError("importing CSV", err)
	}

	zap.L().Info("Splitwise CSV import completed",
		zap.Int("expenses", result.ImportedExpenses),
		zap.Int("payments", result.ImportedPayments),
		zap.Int("placeholders", len(result.CreatedPlaceholders)),
		zap.Int("errors", len(result.Errors)))

	return result, nil
}

func (s *importService) parseSplitwiseRow(record []string, memberNames []string, defaultCurrency string) (*SplitwiseRow, error) {
	if len(record) < fixedColumnCount {
		return nil, fmt.Errorf("row has insufficient columns")
	}

	if strings.TrimSpace(record[0]) == "" {
		return nil, fmt.Errorf("skip")
	}
	if strings.Contains(strings.ToLower(record[1]), "total balance") {
		return nil, fmt.Errorf("skip")
	}

	dateStr := strings.TrimSpace(record[0])
	date, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		date, err = time.Parse("01/02/2006", dateStr)
		if err != nil {
			date, err = time.Parse("2/1/2006", dateStr)
			if err != nil {
				return nil, fmt.Errorf("invalid date format: %s", dateStr)
			}
		}
	}

	costStr := strings.TrimSpace(record[3])
	cost, err := strconv.ParseFloat(costStr, 64)
	// "NaN" and "Inf" are numbers to ParseFloat, and one such bill hides all others of the group.
	if err != nil || math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return nil, fmt.Errorf("invalid cost: %s", costStr)
	}

	currency := cmp.Or(normalizeCurrency(record[4]), defaultCurrency)
	if _, ok := currencySymbols[currency]; !ok {
		return nil, fmt.Errorf("unsupported currency: %s", currency)
	}

	balances := make(map[string]float64)
	for i, memberName := range memberNames {
		colIndex := fixedColumnCount + i
		if colIndex >= len(record) {
			balances[memberName] = 0
			continue
		}

		balanceStr := strings.TrimSpace(record[colIndex])
		if balanceStr == "" {
			balances[memberName] = 0
			continue
		}

		balance, err := strconv.ParseFloat(balanceStr, 64)
		if err != nil || math.IsNaN(balance) || math.IsInf(balance, 0) {
			balances[memberName] = 0
			continue
		}
		balances[memberName] = balance
	}

	return &SplitwiseRow{
		Date:        date,
		Description: strings.TrimSpace(record[1]),
		Category:    strings.TrimSpace(record[2]),
		Cost:        cost,
		Currency:    currency,
		Balances:    balances,
	}, nil
}

// hasNewRow reports whether someone is part of a row that will be added.
func hasNewRow(rows []SplitwiseRow, repeated []bool, name string) bool {
	for i, row := range rows {
		if !repeated[i] && row.Balances[name] != 0 {
			return true
		}
	}
	return false
}

// checkMapping makes sure every name in the file ends up as its own person in the group.
func checkMapping(csvMembers []string, memberMapping map[string]*string, members []models.User) error {
	seenNames, seenIDs := make(map[string]bool), make(map[string]string)
	for _, csvMember := range csvMembers {
		if seenNames[csvMember] {
			return apperrors.InvalidRequest(fmt.Sprintf("The file has two people called %q. Rename one of them and try again.", csvMember))
		}
		seenNames[csvMember] = true

		id, ok := memberMapping[csvMember]
		if !ok {
			return apperrors.InvalidRequest(fmt.Sprintf("Member '%s' is not mapped", csvMember))
		}
		if id == nil || *id == "" {
			continue
		}
		if other := seenIDs[*id]; other != "" {
			return apperrors.InvalidRequest(fmt.Sprintf("%q and %q are matched to the same person.", other, csvMember))
		}
		seenIDs[*id] = csvMember
		if !slices.ContainsFunc(members, func(m models.User) bool { return m.ID == *id }) {
			return apperrors.InvalidRequest(fmt.Sprintf("The person matched to %q is no longer in the group.", csvMember))
		}
	}
	return nil
}

func (s *importService) importExpenseRow(ctx context.Context, repo repository.ExpenseRepository, groupID, importerID string, row SplitwiseRow, memberMapping map[string]string) error {
	expenseID := uuid.New().String()
	cents := func(amount float64) int { return int(math.Round(amount * RoundingFactor)) }

	owed, lent, payerCount := 0, 0, 0
	for _, balance := range row.Balances {
		if c := cents(balance); c > 0 {
			lent += c
			payerCount++
		} else {
			owed -= c
		}
	}
	if payerCount == 0 {
		return fmt.Errorf("skipped %q because nobody owes anything for it", row.Description)
	}
	// Splitwise only gives each person's net amount, so what the payers covered for
	// themselves is divided between them. Everyone's net stays exactly as in the file.
	ownShares := cents(row.Cost) - owed
	if owed != lent || ownShares < 0 {
		return fmt.Errorf("skipped %q because its amounts do not add up", row.Description)
	}

	var payers []models.ExpensePayer
	var splits []models.ExpenseSplit
	addSplit := func(userID string, c int) {
		if c > 0 {
			splits = append(splits, models.ExpenseSplit{ID: uuid.New().String(), ExpenseID: expenseID, UserID: userID, Amount: float64(c) / RoundingFactor})
		}
	}
	for _, memberName := range slices.Sorted(maps.Keys(row.Balances)) {
		userID, c := memberMapping[memberName], cents(row.Balances[memberName])
		if c <= 0 {
			addSplit(userID, -c)
			continue
		}
		share := ownShares / payerCount
		if len(payers) < ownShares%payerCount {
			share++
		}
		payers = append(payers, models.ExpensePayer{ID: uuid.New().String(), ExpenseID: expenseID, UserID: userID, AmountPaid: float64(c+share) / RoundingFactor})
		addSplit(userID, share)
	}

	expense := &models.Expense{
		ID:          expenseID,
		GroupID:     groupID,
		TotalAmount: row.Cost,
		Currency:    row.Currency,
		Description: row.Description,
		Type:        models.ExpenseTypeExactAmount,
		Category:    models.TransactionCategoryExpense,
		DateISO:     row.Date,
		Date:        row.Date.Format("2006-01-02"),
		Time:        "12:00",
		Payers:      payers,
	}
	if len(payers) == 1 {
		expense.PaidByUserID = &payers[0].UserID
	}

	if err := repo.Create(ctx, expense); err != nil {
		return fmt.Errorf("creating expense: %w", err)
	}

	for _, payer := range expense.Payers {
		if err := repo.CreatePayer(ctx, &payer); err != nil {
			return fmt.Errorf("creating payer: %w", err)
		}
	}

	for _, split := range splits {
		if err := repo.CreateSplit(ctx, &split); err != nil {
			return fmt.Errorf("creating split: %w", err)
		}
	}

	return recordChange(ctx, repo, "added", importerID, expense, nil, versionOf(expense, splits))
}

func (s *importService) importPaymentRow(ctx context.Context, repo repository.ExpenseRepository, groupID, importerID string, row SplitwiseRow, memberMapping map[string]string) error {
	expenseID := uuid.New().String()

	var payerID, receiverID string

	for memberName, balance := range row.Balances {
		userID, ok := memberMapping[memberName]
		if !ok {
			continue
		}

		if balance > AmountTolerance {
			payerID = userID
		} else if balance < -AmountTolerance {
			receiverID = userID
		}
	}

	if payerID == "" || receiverID == "" {
		return fmt.Errorf("could not determine payer and receiver for payment")
	}

	expense := &models.Expense{
		ID:           expenseID,
		GroupID:      groupID,
		PaidByUserID: &payerID,
		TotalAmount:  row.Cost,
		Currency:     row.Currency,
		Description:  row.Description,
		Type:         models.ExpenseTypeEqual,
		Category:     models.TransactionCategoryPayment,
		DateISO:      row.Date,
		Date:         row.Date.Format("2006-01-02"),
		Time:         "12:00",
	}

	payer := models.ExpensePayer{
		ID:         uuid.New().String(),
		ExpenseID:  expenseID,
		UserID:     payerID,
		AmountPaid: row.Cost,
	}

	split := models.ExpenseSplit{
		ID:        uuid.New().String(),
		ExpenseID: expenseID,
		UserID:    receiverID,
		Amount:    row.Cost,
	}

	if err := repo.Create(ctx, expense); err != nil {
		return fmt.Errorf("creating payment: %w", err)
	}

	if err := repo.CreatePayer(ctx, &payer); err != nil {
		return fmt.Errorf("creating payment payer: %w", err)
	}

	if err := repo.CreateSplit(ctx, &split); err != nil {
		return fmt.Errorf("creating payment split: %w", err)
	}

	expense.Payers = []models.ExpensePayer{payer}
	return recordChange(ctx, repo, "added", importerID, expense, nil, versionOf(expense, []models.ExpenseSplit{split}))
}
