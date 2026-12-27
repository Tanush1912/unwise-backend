package services

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"go.uber.org/zap"
	"google.golang.org/genai"
)

type ExplanationService interface {
	ExplainTransaction(ctx context.Context, transactionID, userID string) (*models.DebtExplanation, error)
}

type explanationService struct {
	expenseRepo repository.ExpenseRepository
	groupRepo   repository.GroupRepository
	userRepo    repository.UserRepository
	gemini      *Gemini
}

func NewExplanationService(gemini *Gemini, expenseRepo repository.ExpenseRepository, groupRepo repository.GroupRepository, userRepo repository.UserRepository) ExplanationService {
	return &explanationService{expenseRepo: expenseRepo, groupRepo: groupRepo, userRepo: userRepo, gemini: gemini}
}

const explainPrompt = `Unwise is an app where friends split bills. After each bill or payment it works out the fewest payments that settle everyone, so sometimes a person ends up paying someone they never shared a bill with. People find that confusing. Explain what this one entry did, so they can trust it.

WHAT HAPPENED:
%s
EACH PERSON'S TOTAL, BEFORE AND AFTER:
%s
WHO PAYS WHOM, BEFORE:
%s
WHO PAYS WHOM, AFTER:
%s
Write 2 or 3 short sentences:
1. What happened and what it changed for the people involved.
2. Only if someone now pays a different person: say who, and that their own total did not change. If it did change, do not say so.

Style:
- Write like a friend explaining it in a text message. Simple words that a 12 year old understands.
- At most 18 words per sentence. One idea per sentence.
- Use first names and the exact amounts above. Do not calculate new amounts.
- Name people. Never write "everyone", "everyone else", "others" or "both": it is easy to include someone by mistake.
- Never use these words: transaction, debt, obligation, balance, algorithm, simplified, effectively, indirectly, shifted, net, settle.
- Say "gets back" for money someone is owed and "owes" for money they have to pay.

Example: "Savio paid Advait ₹500, so Savio is all clear. Mustafa was going to pay Advait. He now pays Tanush instead, and still owes ₹795 in total."

Return JSON: {"explanation": "string"}`

func (s *explanationService) ExplainTransaction(ctx context.Context, transactionID, userID string) (*models.DebtExplanation, error) {
	expense, err := s.expenseRepo.GetByID(ctx, transactionID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			return nil, apperrors.ExpenseNotFound()
		}
		return nil, apperrors.DatabaseError("getting expense", err)
	}
	if err := RequireGroupMembership(ctx, s.groupRepo, expense.GroupID, userID); err != nil {
		return nil, err
	}
	transactions, err := s.expenseRepo.GetTransactionsByGroupID(ctx, expense.GroupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group transactions", err)
	}
	members, err := s.groupRepo.GetMembers(ctx, expense.GroupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group members", err)
	}
	names := make(map[string]string)
	for _, member := range members {
		names[member.ID] = member.Name
	}
	// People who left still have a name.
	for _, t := range transactions {
		ids := []string{}
		for _, payer := range t.Payers {
			ids = append(ids, payer.UserID)
		}
		for _, split := range t.Splits {
			ids = append(ids, split.UserID)
		}
		for _, id := range ids {
			if names[id] != "" {
				continue
			}
			user, err := s.userRepo.GetByID(ctx, id)
			if err != nil {
				return nil, apperrors.DatabaseError("getting user", err)
			}
			names[id] = user.Name
		}
	}

	couples, err := loadCouples(ctx, s.groupRepo, expense.GroupID)
	if err != nil {
		return nil, err
	}
	before, after := balancesAround(transactions, transactionID, expense.Currency)
	before, after = couples.together(before, userID), couples.together(after, userID)
	bill := describe(expense, names)
	// Who pays whom is the same as in the balances: a couple is one of the two there.
	single := maps.Clone(names)
	for id := range after {
		if partner := couples.partnerOf(id); partner != "" {
			names[id] = coupleName(single[id], single[partner])
		}
	}
	result := &models.DebtExplanation{
		TransactionID: transactionID,
		Before:        debtEdges(calculateSettlementsForCurrency(before, expense.Currency), names),
		After:         debtEdges(calculateSettlementsForCurrency(after, expense.Currency), names),
	}

	prompt := fmt.Sprintf(explainPrompt, bill, describeTotals(before, after, names, expense.Currency), describeDebts(result.Before), describeDebts(result.After))
	// The key covers everything the text is based on, so editing an earlier expense, renaming
	// someone or improving the prompt all lead to a fresh explanation.
	sum := sha256.Sum256([]byte(prompt))
	key := hex.EncodeToString(sum[:])
	if cached, err := s.expenseRepo.GetExplanation(ctx, transactionID, key); err != nil {
		return nil, apperrors.DatabaseError("getting explanation", err)
	} else if cached != "" {
		result.Explanation = cached
		return result, nil
	}

	var reply struct {
		Explanation string `json:"explanation"`
	}
	if err := s.gemini.generate(ctx, GeminiSmartModel, &reply, genai.NewPartFromText(prompt)); err != nil {
		return nil, apperrors.AIServiceError(err)
	}
	result.Explanation = strings.TrimSpace(reply.Explanation)
	if result.Explanation == "" {
		return nil, apperrors.AIServiceError(fmt.Errorf("empty explanation"))
	}
	if err := s.expenseRepo.UpdateExplanation(ctx, transactionID, result.Explanation, key); err != nil {
		zap.L().Error("Failed to cache explanation", zap.String("transaction_id", transactionID), zap.Error(err))
	}
	return result, nil
}

// balancesAround replays the group's history in one currency up to an entry, and returns
// everyone's balance just before and just after it.
func balancesAround(transactions []models.Transaction, targetID, currency string) (before, after map[string]float64) {
	ordered := slices.Clone(transactions)
	slices.SortStableFunc(ordered, func(a, b models.Transaction) int {
		if c := a.DateISO.Compare(b.DateISO); c != 0 {
			return c
		}
		// Imported entries only have a date, so a bill counts as earlier than a payment for it.
		if aBill, bBill := a.Category == models.TransactionCategoryExpense, b.Category == models.TransactionCategoryExpense; aBill != bBill {
			if aBill {
				return -1
			}
			return 1
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	before, after = make(map[string]float64), make(map[string]float64)
	for _, t := range ordered {
		if t.Currency != currency {
			continue
		}
		for _, payer := range t.Payers {
			after[payer.UserID] += payer.AmountPaid
		}
		for _, split := range t.Splits {
			after[split.UserID] -= split.Amount
		}
		if t.ID == targetID {
			return before, after
		}
		for id, balance := range after {
			before[id] = balance
		}
	}
	return before, after
}

func debtEdges(settlements []models.Settlement, names map[string]string) []models.DebtEdge {
	edges := make([]models.DebtEdge, 0, len(settlements))
	for _, s := range settlements {
		edges = append(edges, models.DebtEdge{
			FromUser: models.UserInfo{ID: s.FromUserID, Name: names[s.FromUserID]},
			ToUser:   models.UserInfo{ID: s.ToUserID, Name: names[s.ToUserID]},
			Amount:   s.Amount,
			Currency: s.Currency,
		})
	}
	return edges
}

func describe(expense *models.Expense, names map[string]string) string {
	var b strings.Builder
	if expense.Category == models.TransactionCategoryExpense {
		fmt.Fprintf(&b, "A bill for %q, %s in total.\n", expense.Description, formatMoney(expense.TotalAmount, expense.Currency))
		for _, split := range expense.Splits {
			fmt.Fprintf(&b, "- %s's share: %s\n", names[split.UserID], formatMoney(split.Amount, expense.Currency))
		}
		for _, payer := range expense.Payers {
			fmt.Fprintf(&b, "- %s paid the restaurant or shop %s\n", names[payer.UserID], formatMoney(payer.AmountPaid, expense.Currency))
		}
		return b.String()
	}
	for _, payer := range expense.Payers {
		for _, split := range expense.Splits {
			fmt.Fprintf(&b, "%s paid %s back %s.\n", names[payer.UserID], names[split.UserID], formatMoney(split.Amount, expense.Currency))
		}
	}
	return b.String()
}

func describeTotals(before, after map[string]float64, names map[string]string, currency string) string {
	total := func(amount float64) string {
		amount = math.Round(amount*RoundingFactor) / RoundingFactor
		switch {
		case amount > 0:
			return "gets back " + formatMoney(amount, currency)
		case amount < 0:
			return "owes " + formatMoney(-amount, currency)
		}
		return "all clear"
	}
	ids := []string{}
	for id := range after {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var b strings.Builder
	for _, id := range ids {
		was, is := total(before[id]), total(after[id])
		if was == is {
			fmt.Fprintf(&b, "- %s: %s (no change)\n", names[id], is)
		} else {
			fmt.Fprintf(&b, "- %s: %s, now %s\n", names[id], was, is)
		}
	}
	return b.String()
}

func describeDebts(debts []models.DebtEdge) string {
	if len(debts) == 0 {
		return "- Nobody owes anything.\n"
	}
	var b strings.Builder
	for _, debt := range debts {
		fmt.Fprintf(&b, "- %s pays %s %s\n", debt.FromUser.Name, debt.ToUser.Name, formatMoney(debt.Amount, debt.Currency))
	}
	return b.String()
}
