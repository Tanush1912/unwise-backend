package services

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
)

const (
	maxOpenSuggestions  = 20
	maxSuggestionLength = 100
	maxSuggestionAmount = 1e12
)

type LinkService struct {
	linkRepo    *repository.LinkRepository
	groupRepo   repository.GroupRepository
	userRepo    repository.UserRepository
	expenseRepo repository.ExpenseRepository
	friendRepo  repository.FriendRepository
	userService UserService
	db          *database.DB
}

func NewLinkService(linkRepo *repository.LinkRepository, groupRepo repository.GroupRepository, userRepo repository.UserRepository, expenseRepo repository.ExpenseRepository, friendRepo repository.FriendRepository, userService UserService, db *database.DB) *LinkService {
	return &LinkService{linkRepo, groupRepo, userRepo, expenseRepo, friendRepo, userService, db}
}

// newLinkCode has 80 random bits: too many to guess, and short enough for a simple QR code.
func newLinkCode() string {
	return rand.Text()[:16]
}

func (s *LinkService) GroupCode(ctx context.Context, groupID, userID string, reset bool) (string, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return "", err
	}
	code, err := s.linkRepo.GroupCode(ctx, groupID, newLinkCode(), reset)
	if err != nil {
		return "", apperrors.DatabaseError("getting group link", err)
	}
	return code, nil
}

func (s *LinkService) HidesBills(ctx context.Context, groupID string) (bool, error) {
	hides, err := s.linkRepo.HidesBills(ctx, groupID)
	if err != nil {
		return false, apperrors.DatabaseError("getting link setting", err)
	}
	return hides, nil
}

func (s *LinkService) SetHidesBills(ctx context.Context, groupID, userID string, hides bool) error {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return err
	}
	if err := s.linkRepo.SetHidesBills(ctx, groupID, hides); err != nil {
		return apperrors.DatabaseError("saving link setting", err)
	}
	return nil
}

func (s *LinkService) FriendCode(ctx context.Context, userID string, reset bool) (string, error) {
	code, err := s.linkRepo.FriendCode(ctx, userID, newLinkCode(), reset)
	if err != nil {
		return "", apperrors.DatabaseError("getting friend link", err)
	}
	return code, nil
}

// GroupByCode is for code that acts on a group before its page is shown.
func (s *LinkService) GroupByCode(ctx context.Context, code string) (string, error) {
	return s.groupByCode(ctx, code)
}

func (s *LinkService) groupByCode(ctx context.Context, code string) (string, error) {
	groupID, err := s.linkRepo.GroupByCode(ctx, code)
	if err != nil {
		return "", apperrors.DatabaseError("finding group link", err)
	}
	if groupID == "" {
		return "", apperrors.LinkNotFound()
	}
	return groupID, nil
}

// publicName hides the address of people whose name was never set.
func publicName(name string) string {
	name, _, _ = strings.Cut(name, "@")
	return name
}

// sharedNames is all that a link shows when the group hides its bills: who can be joined as.
func (s *LinkService) sharedNames(ctx context.Context, group *models.Group) (*models.SharedGroup, error) {
	shared := &models.SharedGroup{
		ID: group.ID, Name: group.Name, AvatarURL: group.AvatarURL, Currency: group.DefaultCurrency, HidesBills: true,
		Members: []models.SharedMember{}, Debts: []models.DebtEdge{}, Bills: []models.SharedBill{}, Suggestions: []models.Suggestion{}, Couples: [][]string{},
	}
	for _, member := range group.Members {
		if member.IsPlaceholder {
			shared.Members = append(shared.Members, models.SharedMember{ID: member.ID, Name: publicName(member.Name), AvatarURL: member.AvatarURL, IsGuest: true})
		}
	}
	var err error
	if shared.HasOpenTab, err = s.linkRepo.HasOpenTab(ctx, group.ID); err != nil {
		return nil, apperrors.DatabaseError("checking for an open tab", err)
	}
	return shared, nil
}

// SharedGroup is shown to people who are not signed in.
func (s *LinkService) SharedGroup(ctx context.Context, code string) (*models.SharedGroup, error) {
	groupID, err := s.groupByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	group, err := s.groupRepo.GetByID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group", err)
	}
	if hides, err := s.HidesBills(ctx, groupID); err != nil {
		return nil, err
	} else if hides {
		return s.sharedNames(ctx, group)
	}
	balances, err := s.expenseRepo.GetGroupMemberBalances(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting balances", err)
	}
	transactions, err := s.expenseRepo.GetTransactionsByGroupID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting transactions", err)
	}

	shared := &models.SharedGroup{
		ID: group.ID, Name: group.Name, AvatarURL: group.AvatarURL, Currency: group.DefaultCurrency,
		Suggestions: []models.Suggestion{},
		Members:     []models.SharedMember{}, Debts: []models.DebtEdge{}, Bills: []models.SharedBill{},
	}
	people := make(map[string]models.UserInfo)
	for _, member := range group.Members {
		name := publicName(member.Name)
		people[member.ID] = models.UserInfo{ID: member.ID, Name: name, AvatarURL: member.AvatarURL}
		shared.Members = append(shared.Members, models.SharedMember{ID: member.ID, Name: name, AvatarURL: member.AvatarURL, IsGuest: member.IsPlaceholder})
	}
	person := func(id string) models.UserInfo {
		if info, ok := people[id]; ok {
			return info
		}
		return models.UserInfo{ID: id, Name: "Someone who left"}
	}
	couples, err := loadCouples(ctx, s.groupRepo, groupID)
	if err != nil {
		return nil, err
	}
	couplesByID := map[string]models.UserInfo{}
	shared.Couples = append([][]string{}, couples...)
	for id, info := range people {
		if partner, ok := people[couples.partnerOf(id)]; ok {
			info.Name = coupleName(info.Name, partner.Name)
			couplesByID[id] = info
		}
	}
	debtor := func(id string) models.UserInfo {
		if info, ok := couplesByID[id]; ok {
			return info
		}
		return person(id)
	}
	for _, debt := range settlementsFor(couples.combine(balances, "")) {
		shared.Debts = append(shared.Debts, models.DebtEdge{FromUser: debtor(debt.FromUserID), ToUser: debtor(debt.ToUserID), Amount: debt.Amount, Currency: debt.Currency})
	}
	receiptItems, err := s.expenseRepo.GetReceiptItemsByGroup(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting receipt items", err)
	}
	claims, err := s.linkRepo.Claims(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting claims", err)
	}
	for _, t := range transactions {
		bill := models.SharedBill{
			Version: t.UpdatedAt,
			ID:      t.ID, Description: t.Expense.Description, Amount: t.TotalAmount, Currency: t.Currency, Date: t.Date,
			IsPayment: t.Category != models.TransactionCategoryExpense, PaidBy: []string{}, Shares: map[string]float64{},
		}
		// A payment's own text can hold the address of someone without a name.
		if bill.IsPayment && len(t.Payers) > 0 && len(t.Splits) > 0 {
			bill.Description = fmt.Sprintf("Payment from %s to %s", person(t.Payers[0].UserID).Name, person(t.Splits[0].UserID).Name)
		}
		for _, payer := range t.Payers {
			bill.PaidBy = append(bill.PaidBy, payer.UserID)
		}
		for _, split := range t.Splits {
			bill.Shares[split.UserID] += split.Amount
		}
		for _, item := range receiptItems[t.ID] {
			line := models.SharedItem{Name: item.Name, Price: item.Price, People: []string{}}
			for _, assignment := range item.Assignments {
				line.People = append(line.People, assignment.UserID)
			}
			bill.Items = append(bill.Items, line)
		}
		// The form cannot change these, so there is nothing to pick.
		if !hasEveryone(receiptItems[t.ID]) {
			bill.Items = nil
		}
		for _, claim := range claims {
			if claim.ExpenseID == t.ID {
				if bill.Claims == nil {
					bill.Claims = map[string][]int{}
				}
				bill.Claims[claim.UserID] = claim.Items
			}
		}
		shared.Bills = append(shared.Bills, bill)
	}
	if shared.Suggestions, err = s.linkRepo.Suggestions(ctx, groupID); err != nil {
		return nil, apperrors.DatabaseError("getting suggestions", err)
	}
	if shared.HasOpenTab, err = s.linkRepo.HasOpenTab(ctx, groupID); err != nil {
		return nil, apperrors.DatabaseError("checking for an open tab", err)
	}
	return shared, nil
}

// Suggest records a bill from someone who is not signed in. It moves no money by itself.
func (s *LinkService) Suggest(ctx context.Context, code string, suggestion models.Suggestion) error {
	groupID, err := s.groupByCode(ctx, code)
	if err != nil {
		return err
	}
	suggestion.ID = uuid.NewString()
	suggestion.Description = strings.TrimSpace(suggestion.Description)
	suggestion.Amount = math.Round(suggestion.Amount*RoundingFactor) / RoundingFactor
	if length := utf8.RuneCountInString(suggestion.Description); length == 0 || length > maxSuggestionLength {
		return apperrors.InvalidRequest("Say what the bill was for, in a few words.")
	}
	// Written so that it also refuses NaN.
	if !(suggestion.Amount > 0 && suggestion.Amount <= maxSuggestionAmount) {
		return apperrors.InvalidRequest("Enter how much it was.")
	}
	if _, ok := currencySymbols[suggestion.Currency]; !ok {
		return apperrors.InvalidRequest("Unsupported currency.")
	}
	members, err := s.groupRepo.GetMembers(ctx, groupID)
	if err != nil {
		return apperrors.DatabaseError("getting members", err)
	}
	isGuest, isPayerHere := false, false
	for _, member := range members {
		isGuest = isGuest || member.ID == suggestion.SuggestedBy && member.IsPlaceholder
		isPayerHere = isPayerHere || member.ID == suggestion.PaidBy
	}
	if !isGuest || !isPayerHere {
		return apperrors.InvalidRequest("Pick who you are first.")
	}
	added, err := s.linkRepo.AddSuggestion(ctx, groupID, suggestion, maxOpenSuggestions)
	if err != nil {
		return apperrors.DatabaseError("adding suggestion", err)
	}
	if !added {
		return apperrors.InvalidRequest("This group has a lot of suggestions waiting. Ask someone to look at them first.")
	}
	return nil
}

// hasEveryone is false for receipts from before it was stored who had what.
func hasEveryone(items []models.ReceiptItem) bool {
	return !slices.ContainsFunc(items, func(item models.ReceiptItem) bool { return len(item.Assignments) == 0 })
}

// Claim records what someone who is not signed in had on a receipt. It moves no money by itself.
func (s *LinkService) Claim(ctx context.Context, code string, claim models.ItemClaim) error {
	groupID, err := s.groupByCode(ctx, code)
	if err != nil {
		return err
	}
	if hides, err := s.HidesBills(ctx, groupID); err != nil {
		return err
	} else if hides {
		return apperrors.ExpenseNotFound()
	}
	members, err := s.groupRepo.GetMembers(ctx, groupID)
	if err != nil {
		return apperrors.DatabaseError("getting members", err)
	}
	if !slices.ContainsFunc(members, func(m models.User) bool { return m.ID == claim.UserID && m.IsPlaceholder }) {
		return apperrors.InvalidRequest("Pick who you are first.")
	}
	expense, err := s.expenseRepo.GetByID(ctx, claim.ExpenseID)
	if apperrors.IsNotFoundError(err) || err == nil && expense.GroupID != groupID {
		return apperrors.ExpenseNotFound()
	} else if err != nil {
		return apperrors.DatabaseError("getting expense", err)
	}
	if !hasEveryone(expense.ReceiptItems) {
		return apperrors.InvalidRequest("This is not on the bill.")
	}
	slices.Sort(claim.Items)
	claim.Items = slices.Compact(append([]int{}, claim.Items...))
	for _, i := range claim.Items {
		// A line that takes something off belongs to the bill, not to a person.
		if i < 0 || i >= len(expense.ReceiptItems) || expense.ReceiptItems[i].Price <= 0 {
			return apperrors.InvalidRequest("This is not on the bill.")
		}
	}
	added, err := s.linkRepo.AddClaim(ctx, groupID, claim)
	if err != nil {
		return apperrors.DatabaseError("adding claim", err)
	}
	if !added {
		return apperrors.InvalidRequest("Someone has just changed this bill. Look at it again.")
	}
	return nil
}

func (s *LinkService) Claims(ctx context.Context, groupID, userID string) ([]models.ItemClaim, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	claims, err := s.linkRepo.Claims(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting claims", err)
	}
	return claims, nil
}

func (s *LinkService) DeleteClaim(ctx context.Context, groupID, userID string, claim models.ItemClaim) error {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return err
	}
	if err := s.linkRepo.DeleteClaim(ctx, groupID, claim); err != nil {
		return apperrors.DatabaseError("deleting claim", err)
	}
	return nil
}

func (s *LinkService) Suggestions(ctx context.Context, groupID, userID string) ([]models.Suggestion, error) {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return nil, err
	}
	suggestions, err := s.linkRepo.Suggestions(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting suggestions", err)
	}
	return suggestions, nil
}

func (s *LinkService) DeleteSuggestion(ctx context.Context, groupID, userID, id string) error {
	if err := RequireGroupMembership(ctx, s.groupRepo, groupID, userID); err != nil {
		return err
	}
	if err := s.linkRepo.DeleteSuggestion(ctx, groupID, id); err != nil {
		return apperrors.DatabaseError("deleting suggestion", err)
	}
	return nil
}

// JoinGroup adds the user to the group. With a guest ID they also take over that guest's history.
func (s *LinkService) JoinGroup(ctx context.Context, code, userID, email, name, guestID string) (string, error) {
	groupID, err := s.groupByCode(ctx, code)
	if err != nil {
		return "", err
	}
	// Following a link can be the very first thing a new account does.
	if _, err := s.userService.EnsureUser(ctx, userID, email, name); err != nil {
		return "", apperrors.DatabaseError("ensuring user exists", err)
	}
	err = s.db.WithTx(ctx, func(q database.Querier) error {
		groupRepo := s.groupRepo.WithTx(q)
		if err := groupRepo.Lock(ctx, groupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		if err := groupRepo.AddMember(ctx, groupID, userID); err != nil {
			return apperrors.DatabaseError("joining group", err)
		}
		if guestID == "" {
			return nil
		}
		// The code only opens this group, so the guest has to be in it.
		isHere, err := groupRepo.IsMember(ctx, groupID, guestID)
		if err != nil {
			return apperrors.DatabaseError("checking guest", err)
		}
		claimed := false
		if isHere {
			if claimed, err = s.userRepo.WithTx(q).ClaimPlaceholder(ctx, guestID, userID, userID); err != nil {
				return apperrors.DatabaseError("claiming guest", err)
			}
		}
		if !claimed {
			return apperrors.InvalidRequest("Someone else already joined as this person. Pick another name.")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return groupID, nil
}

func (s *LinkService) friendByCode(ctx context.Context, code string) (*models.User, error) {
	friendID, err := s.linkRepo.UserByCode(ctx, code)
	if err != nil {
		return nil, apperrors.DatabaseError("finding friend link", err)
	}
	if friendID == "" {
		return nil, apperrors.LinkNotFound()
	}
	friend, err := s.userRepo.GetByID(ctx, friendID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting friend", err)
	}
	return friend, nil
}

// SharedProfile is shown to people who are not signed in.
func (s *LinkService) SharedProfile(ctx context.Context, code string) (*models.UserInfo, error) {
	friend, err := s.friendByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	return &models.UserInfo{ID: friend.ID, Name: publicName(friend.Name), AvatarURL: friend.AvatarURL}, nil
}

// AddFriend makes both people friends of each other.
func (s *LinkService) AddFriend(ctx context.Context, code, userID, email, name string) (*models.UserInfo, error) {
	friend, err := s.friendByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	if friend.ID == userID {
		return nil, apperrors.InvalidRequest("That's your own code.")
	}
	if _, err := s.userService.EnsureUser(ctx, userID, email, name); err != nil {
		return nil, apperrors.DatabaseError("ensuring user exists", err)
	}
	for _, pair := range [][2]string{{userID, friend.ID}, {friend.ID, userID}} {
		if err := s.friendRepo.Add(ctx, pair[0], pair[1]); err != nil {
			return nil, apperrors.DatabaseError("adding friend", err)
		}
	}
	return &models.UserInfo{ID: friend.ID, Name: publicName(friend.Name), AvatarURL: friend.AvatarURL}, nil
}
