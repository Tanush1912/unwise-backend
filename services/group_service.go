package services

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type GroupService interface {
	GetByID(ctx context.Context, groupID, userID string) (*models.Group, error)
	GetByUserID(ctx context.Context, userID string) ([]models.Group, error)
	GetDetailedByUserID(ctx context.Context, userID string) ([]models.Group, error)
	Create(ctx context.Context, userID string, name string, groupType models.GroupType, currency string, memberEmails, guests []string) (*models.Group, error)
	Update(ctx context.Context, groupID, userID string, name string, groupType models.GroupType) (*models.Group, error)
	UpdateGroupAvatar(ctx context.Context, groupID, userID, avatarURL string) (*models.Group, error)
	UpdateDefaultCurrency(ctx context.Context, groupID, userID, currency string) (*models.Group, error)
	SetDefaultSplit(ctx context.Context, groupID, userID string, split *models.DefaultSplit) error
	SetCouple(ctx context.Context, groupID, userID, a, b string, isTogether bool) error
	Delete(ctx context.Context, groupID, userID string) error
	AddMember(ctx context.Context, groupID, userID, newMemberEmail string) error
	AddPlaceholderMember(ctx context.Context, groupID, userID, name string) error
	RemoveMember(ctx context.Context, groupID, userID, memberToRemoveID string) error
	GetTransactions(ctx context.Context, groupID, userID string) ([]models.Transaction, error)
	CreateSettlements(ctx context.Context, groupID, requesterID string, payments []models.Settlement, mustBeOwed bool, payerNet *float64, at *time.Time) ([]models.Expense, error)
	GetBalancesEdgeList(ctx context.Context, groupID, userID, convertTo string) (*models.GroupBalancesEdgeResponse, error)
}

type groupService struct {
	groupRepo         repository.GroupRepository
	userRepo          repository.UserRepository
	expenseRepo       repository.ExpenseRepository
	settlementService SettlementService
	rateService       *RateService
	db                *database.DB
}

func NewGroupService(groupRepo repository.GroupRepository, userRepo repository.UserRepository, expenseRepo repository.ExpenseRepository, settlementService SettlementService, rateService *RateService, db *database.DB) GroupService {
	return &groupService{
		groupRepo:         groupRepo,
		userRepo:          userRepo,
		expenseRepo:       expenseRepo,
		settlementService: settlementService,
		rateService:       rateService,
		db:                db,
	}
}

func (s *groupService) requireMembership(ctx context.Context, groupID, userID string) error {
	return RequireGroupMembership(ctx, s.groupRepo, groupID, userID)
}

func (s *groupService) GetByID(ctx context.Context, groupID, userID string) (*models.Group, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	group, err := s.groupRepo.GetByID(ctx, groupID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			return nil, apperrors.GroupNotFound()
		}
		return nil, apperrors.DatabaseError("getting group", err)
	}

	balances, err := s.expenseRepo.GetGroupMemberBalances(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group member balances", err)
	}
	for i := range group.Members {
		group.Members[i].Balance = balances[group.Members[i].ID][group.DefaultCurrency]
	}
	if group.Couples, err = loadCouples(ctx, s.groupRepo, groupID); err != nil {
		return nil, err
	}

	return group, nil
}

func (s *groupService) GetByUserID(ctx context.Context, userID string) ([]models.Group, error) {
	groups, err := s.groupRepo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting groups", err)
	}

	if groups == nil {
		groups = []models.Group{}
	}
	return groups, nil
}

func (s *groupService) GetDetailedByUserID(ctx context.Context, userID string) ([]models.Group, error) {
	groups, err := s.groupRepo.GetGroupsDetailedByUserID(ctx, userID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting detailed groups", err)
	}
	return groups, nil
}

func (s *groupService) Create(ctx context.Context, userID string, name string, groupType models.GroupType, currency string, members, guests []string) (*models.Group, error) {
	isPicked := groupType != ""
	if !isPicked {
		groupType = models.GroupTypeOther
	}

	if currency == "" {
		currency = "INR"
	}
	if _, ok := currencySymbols[currency]; !ok {
		return nil, apperrors.InvalidRequest("Unsupported currency.")
	}

	group := &models.Group{
		ID:              uuid.New().String(),
		Name:            name,
		Type:            groupType,
		IsTypePicked:    isPicked,
		DefaultCurrency: currency,
	}

	err := s.db.WithTx(ctx, func(q database.Querier) error {
		txRepo := s.groupRepo.WithTx(q)
		if err := txRepo.Create(ctx, group); err != nil {
			return apperrors.DatabaseError("creating group", err)
		}

		if err := txRepo.AddMember(ctx, group.ID, userID); err != nil {
			return apperrors.DatabaseError("adding creator to group", err)
		}

		txUserRepo := s.userRepo.WithTx(q)
		for _, member := range members {
			user, err := findPerson(ctx, txUserRepo, userID, member)
			if err != nil {
				return err
			}
			if user.ID != userID {
				if err := txRepo.AddMember(ctx, group.ID, user.ID); err != nil {
					return apperrors.DatabaseError("adding member to group", err)
				}
			}
		}
		for _, name := range guests {
			if name = strings.TrimSpace(name); name == "" || utf8.RuneCountInString(name) > maxGuestName {
				return apperrors.InvalidRequest("A guest needs a short name.")
			}
			if err := s.addGuest(ctx, txUserRepo, txRepo, group.ID, name); err != nil {
				return err
			}
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return s.groupRepo.GetByID(ctx, group.ID)
}

// Update changes what is given, a name or a type.
func (s *groupService) Update(ctx context.Context, groupID, userID string, name string, groupType models.GroupType) (*models.Group, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}
	if err := s.groupRepo.Update(ctx, groupID, name, groupType); err != nil {
		return nil, apperrors.DatabaseError("updating group", err)
	}
	group, err := s.groupRepo.GetByID(ctx, groupID)
	if apperrors.IsNotFoundError(err) {
		return nil, apperrors.GroupNotFound()
	} else if err != nil {
		return nil, apperrors.DatabaseError("getting group", err)
	}
	return group, nil
}

func (s *groupService) UpdateGroupAvatar(ctx context.Context, groupID, userID, avatarURL string) (*models.Group, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	if err := s.groupRepo.UpdateAvatarURL(ctx, groupID, avatarURL); err != nil {
		return nil, apperrors.DatabaseError("updating group avatar", err)
	}

	return s.groupRepo.GetByID(ctx, groupID)
}

func (s *groupService) UpdateDefaultCurrency(ctx context.Context, groupID, userID, currency string) (*models.Group, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	if _, ok := currencySymbols[currency]; !ok {
		return nil, apperrors.InvalidRequest("Unsupported currency.")
	}

	if err := s.groupRepo.UpdateDefaultCurrency(ctx, groupID, currency); err != nil {
		return nil, apperrors.DatabaseError("updating group default currency", err)
	}

	return s.groupRepo.GetByID(ctx, groupID)
}

// SetDefaultSplit saves how new bills are split, or forgets it when the split is nil.
func (s *groupService) SetDefaultSplit(ctx context.Context, groupID, userID string, split *models.DefaultSplit) error {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return err
	}
	if split != nil {
		members, err := s.groupRepo.GetMembers(ctx, groupID)
		if err != nil {
			return apperrors.DatabaseError("getting members", err)
		}
		split.MemberIDs = []string{}
		for _, member := range members {
			split.MemberIDs = append(split.MemberIDs, member.ID)
		}
		if !isValidDefaultSplit(split) {
			return apperrors.InvalidRequest("This split cannot be saved for new bills.")
		}
	}
	if err := s.groupRepo.SetDefaultSplit(ctx, groupID, split); err != nil {
		return apperrors.DatabaseError("setting default split", err)
	}
	return nil
}

func isValidDefaultSplit(split *models.DefaultSplit) bool {
	total := 0.0
	for id, weight := range split.Weights {
		// Written so that it also refuses NaN.
		if !(weight > 0 && weight <= 10000) || !slices.Contains(split.MemberIDs, id) {
			return false
		}
		total += weight
	}
	switch split.Method {
	case "equally", "shares":
		return total > 0
	case "percentage":
		return math.Abs(total-100) < 0.005
	}
	return false
}

func (s *groupService) Delete(ctx context.Context, groupID, userID string) error {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return err
	}

	return s.db.WithTx(ctx, func(q database.Querier) error {
		groupRepo := s.groupRepo.WithTx(q)
		if err := groupRepo.Lock(ctx, groupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		balances, err := s.expenseRepo.WithTx(q).GetGroupMemberBalances(ctx, groupID)
		if err != nil {
			return apperrors.DatabaseError("calculating balances", err)
		}
		couples, err := loadCouples(ctx, groupRepo, groupID)
		if err != nil {
			return err
		}
		if len(settlementsFor(couples.combine(balances, userID))) > 0 {
			return apperrors.CannotDeleteGroupWithDebts()
		}
		// Each balance by itself: an old bill that does not add up leaves money that nobody owes.
		if hasBalance(balances) {
			return apperrors.InvalidRequest("Two people in this group still owe each other money. If they are a couple, separate them in the group settings first.")
		}
		if err := groupRepo.Delete(ctx, groupID); err != nil {
			return apperrors.DatabaseError("deleting group", err)
		}
		return nil
	})
}

func hasBalance(balances map[string]map[string]float64) bool {
	for _, currencies := range balances {
		for _, amount := range currencies {
			if math.Abs(amount) >= 0.005 {
				return true
			}
		}
	}
	return false
}

// findPerson takes an email address, or the ID of someone this person knows already: a friend, or
// someone in one of their groups. Anyone else's ID is as good as unknown.
func findPerson(ctx context.Context, users repository.UserRepository, userID, who string) (*models.User, error) {
	who = strings.TrimSpace(who)
	find := users.GetByEmail
	if !strings.Contains(who, "@") {
		find = func(ctx context.Context, id string) (*models.User, error) { return users.GetKnown(ctx, userID, id) }
	}
	user, err := find(ctx, who)
	if apperrors.IsNotFoundError(err) {
		return nil, apperrors.UserNotFoundByEmail(who)
	} else if err != nil {
		return nil, apperrors.DatabaseError("finding user", err)
	}
	return user, nil
}

func (s *groupService) AddMember(ctx context.Context, groupID, userID, member string) error {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return err
	}

	user, err := findPerson(ctx, s.userRepo, userID, member)
	if err != nil {
		return err
	}

	if err := s.groupRepo.AddMember(ctx, groupID, user.ID); err != nil {
		zap.L().Error("Failed to add member to group", zap.String("user_id", user.ID), zap.String("group_id", groupID), zap.Error(err))
		if apperrors.IsDuplicateError(err) {
			return apperrors.AlreadyMember()
		}
		return apperrors.DatabaseError("adding member", err)
	}

	zap.L().Info("Successfully added member to group", zap.String("user_id", user.ID), zap.String("group_id", groupID))
	return nil
}

func (s *groupService) AddPlaceholderMember(ctx context.Context, groupID, userID, name string) error {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return err
	}

	return s.db.WithTx(ctx, func(q database.Querier) error {
		return s.addGuest(ctx, s.userRepo.WithTx(q), s.groupRepo.WithTx(q), groupID, name)
	})
}

const maxGuestName = 50

// addGuest adds someone without an account, who can join as themselves later.
func (s *groupService) addGuest(ctx context.Context, users repository.UserRepository, groups repository.GroupRepository, groupID, name string) error {
	guest := &models.User{ID: uuid.NewString(), Name: name, IsPlaceholder: true}
	if err := users.Create(ctx, guest); err != nil {
		return apperrors.DatabaseError("creating guest", err)
	}
	if err := groups.AddMember(ctx, groupID, guest.ID); err != nil {
		return apperrors.DatabaseError("adding guest", err)
	}
	return nil
}

func (s *groupService) RemoveMember(ctx context.Context, groupID, userID, memberToRemoveID string) error {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return err
	}

	return s.db.WithTx(ctx, func(q database.Querier) error {
		groupRepo := s.groupRepo.WithTx(q)
		if err := groupRepo.Lock(ctx, groupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		// Under the lock, so a bill that is being saved for them counts.
		balances, err := s.calculateBalances(ctx, s.expenseRepo.WithTx(q), groupID)
		if err != nil {
			return apperrors.DatabaseError("calculating balances", err)
		}
		for _, b := range balances {
			if b.UserID != memberToRemoveID || math.Abs(b.OwedAmount) <= BalanceThreshold {
				continue
			}
			couples, err := loadCouples(ctx, groupRepo, groupID)
			if err != nil {
				return err
			}
			if couples.partnerOf(memberToRemoveID) != "" {
				return apperrors.InvalidRequest("They settle together with someone. Separate them in the group's settings first, and settle what is left between the two.")
			}
			return apperrors.CannotRemoveMemberWithBalance()
		}
		if err := groupRepo.RemoveMember(ctx, groupID, memberToRemoveID, userID != memberToRemoveID); err != nil {
			return apperrors.DatabaseError("removing member", err)
		}
		return nil
	})
}

func (s *groupService) GetTransactions(ctx context.Context, groupID, userID string) ([]models.Transaction, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	transactions, err := s.expenseRepo.GetTransactionsByGroupID(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting transactions", err)
	}
	receiptItems, err := s.expenseRepo.GetReceiptItemsByGroup(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting receipt items", err)
	}

	enrichedTransactions := make([]models.Transaction, 0, len(transactions))
	userCache := make(map[string]*models.User)

	for _, t := range transactions {
		enriched := t
		enriched.ReceiptItems = receiptItems[t.ID]

		if t.Category == models.TransactionCategoryPayment || t.Category == models.TransactionCategoryRepayment {
			enriched.Type = "repayment"
		} else {
			enriched.Type = "expense"
		}

		if t.PaidByUserID != nil {
			if t.PaidByUser == nil {
				paidByUser, err := s.getUserWithCache(ctx, *t.PaidByUserID, userCache)
				if err == nil {
					enriched.PaidByUser = paidByUser
				}
			}
		} else if len(t.Payers) > 0 {
			paidByUserID := t.Payers[0].UserID
			paidByUser, err := s.getUserWithCache(ctx, paidByUserID, userCache)
			if err == nil {
				enriched.PaidByUser = paidByUser
			}
		}

		var userSplitAmount float64
		var userPaidAmount float64
		var userIsPayer, userIsRecipient bool

		for _, payer := range t.Payers {
			if payer.UserID == userID {
				userIsPayer = true
				userPaidAmount = payer.AmountPaid
			}
		}

		if t.Category == models.TransactionCategoryPayment || t.Category == models.TransactionCategoryRepayment {
			for _, split := range t.Splits {
				if split.UserID == userID {
					userIsRecipient = true
					userSplitAmount = split.Amount
					break
				}
			}
		} else {
			for _, split := range t.Splits {
				if split.UserID == userID {
					userSplitAmount = split.Amount
					break
				}
			}
		}

		enriched.UserShare = math.Round(userSplitAmount*RoundingFactor) / RoundingFactor
		enriched.UserIsPayer = userIsPayer
		enriched.UserIsRecipient = userIsRecipient

		netAmount := userPaidAmount - userSplitAmount
		enriched.UserNetAmount = math.Round(netAmount*RoundingFactor) / RoundingFactor
		enriched.UserIsOwed = netAmount > BalanceThreshold
		enriched.UserIsLent = netAmount > BalanceThreshold

		for i := range enriched.Splits {
			splitUser, err := s.getUserWithCache(ctx, enriched.Splits[i].UserID, userCache)
			if err == nil {
				enriched.Splits[i].UserName = splitUser.Name
			}
		}

		enrichedTransactions = append(enrichedTransactions, enriched)
	}

	return enrichedTransactions, nil
}

func (s *groupService) calculateBalances(ctx context.Context, expenseRepo repository.ExpenseRepository, groupID string) ([]models.Balance, error) {
	balancesByCurrency, err := expenseRepo.GetGroupMemberBalances(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group member balances", err)
	}

	var result []models.Balance
	for userID, currencyMap := range balancesByCurrency {
		for _, balance := range currencyMap {
			roundedBalance := math.Round(balance*RoundingFactor) / RoundingFactor
			if math.Abs(roundedBalance) > BalanceThreshold {
				result = append(result, models.Balance{
					UserID:     userID,
					OwedAmount: roundedBalance,
				})
			}
		}
	}

	return result, nil
}

func (s *groupService) GetBalancesEdgeList(ctx context.Context, groupID, userID, convertTo string) (*models.GroupBalancesEdgeResponse, error) {
	if err := s.requireMembership(ctx, groupID, userID); err != nil {
		return nil, err
	}

	settlements, err := s.settlementService.CalculateSettlements(ctx, groupID, userID)
	if err != nil {
		return nil, apperrors.InternalError(fmt.Errorf("calculating settlements: %w", err))
	}

	couples, err := loadCouples(ctx, s.groupRepo, groupID)
	if err != nil {
		return nil, err
	}
	debts := make([]models.DebtEdge, 0)
	userCache := make(map[string]*models.User)

	for _, settlement := range settlements {
		fromUser, err := s.getUserWithCache(ctx, settlement.FromUserID, userCache)
		if err != nil {
			return nil, apperrors.DatabaseError("getting from user", err)
		}

		toUser, err := s.getUserWithCache(ctx, settlement.ToUserID, userCache)
		if err != nil {
			return nil, apperrors.DatabaseError("getting to user", err)
		}

		names := map[string]string{fromUser.ID: fromUser.Name, toUser.ID: toUser.Name}
		for id, name := range names {
			if partnerID := couples.partnerOf(id); partnerID != "" {
				partner, err := s.getUserWithCache(ctx, partnerID, userCache)
				if err != nil {
					return nil, apperrors.DatabaseError("getting partner", err)
				}
				names[id] = coupleName(name, partner.Name)
			}
		}

		debts = append(debts, models.DebtEdge{
			FromUser: models.UserInfo{
				ID:        fromUser.ID,
				Name:      names[fromUser.ID],
				AvatarURL: fromUser.AvatarURL,
			},
			ToUser: models.UserInfo{
				ID:        toUser.ID,
				Name:      names[toUser.ID],
				AvatarURL: toUser.AvatarURL,
			},
			Amount:   settlement.Amount,
			Currency: settlement.Currency,
		})
	}

	if convertTo != "" {
		if _, ok := currencySymbols[convertTo]; !ok {
			return nil, apperrors.InvalidRequest("Unsupported currency.")
		}
		debts, err = s.rateService.Simplify(ctx, debts, convertTo)
		if err != nil {
			return nil, apperrors.ExchangeRatesUnavailable(err)
		}
	}

	return &models.GroupBalancesEdgeResponse{Debts: debts}, nil
}

func (s *groupService) getUserWithCache(ctx context.Context, userID string, cache map[string]*models.User) (*models.User, error) {
	if user, ok := cache[userID]; ok {
		return user, nil
	}

	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			return nil, apperrors.UserNotFound()
		}
		return nil, apperrors.DatabaseError("getting user", err)
	}

	cache[userID] = user
	return user, nil
}

// netIn is what someone is owed in one currency, or owes when it is below zero.
func netIn(debts []models.Settlement, userID, currency string) float64 {
	net := 0.0
	for _, debt := range debts {
		if debt.Currency != currency {
			continue
		}
		if debt.ToUserID == userID {
			net += debt.Amount
		} else if debt.FromUserID == userID {
			net -= debt.Amount
		}
	}
	return net
}

// CreateSettlements records payments between members. They are saved together, so a debt
// spread over several currencies is never left half settled. With mustBeOwed, each one has to
// match a current debt, so settling the same debt from two phones cannot reverse it.
// With payerNet, the payer's balance has to be what the person who typed the payment saw.
func (s *groupService) CreateSettlements(ctx context.Context, groupID, requesterID string, payments []models.Settlement, mustBeOwed bool, payerNet *float64, at *time.Time) ([]models.Expense, error) {
	if err := s.requireMembership(ctx, groupID, requesterID); err != nil {
		return nil, err
	}
	members, err := s.groupRepo.GetMembers(ctx, groupID)
	if err != nil {
		return nil, apperrors.DatabaseError("getting group members", err)
	}
	names := make(map[string]string)
	for _, member := range members {
		names[member.ID] = member.Name
	}

	now := time.Now()
	if at != nil {
		now = now.In(at.Location())
	}
	expenses := make([]models.Expense, 0, len(payments))
	for _, payment := range payments {
		if payment.Amount <= 0 {
			return nil, apperrors.InvalidAmount("Amount must be greater than zero.")
		}
		for _, id := range []string{payment.FromUserID, payment.ToUserID} {
			if names[id] != "" {
				continue
			}
			// Someone who left can still have a debt, for example after an old bill was
			// corrected. The check against current debts below keeps everyone else out.
			user, err := s.userRepo.GetByID(ctx, id)
			if !mustBeOwed || err != nil {
				return nil, apperrors.NotGroupMember()
			}
			names[id] = user.Name
		}
		if payment.FromUserID == payment.ToUserID {
			return nil, apperrors.CannotSettleToSelf()
		}
		// The database would store half a cent as a whole one, after the check against the debt.
		cents := math.Round(payment.Amount * RoundingFactor)
		// Above ten billion, multiplying is less exact than that, so an exact amount always counts.
		if cents < 1 || math.Abs(payment.Amount*RoundingFactor-cents) > 1e-4 && cents/RoundingFactor != payment.Amount {
			return nil, apperrors.InvalidRequest("Amounts can have two decimals.")
		}
		currency, err := resolveCurrency(ctx, s.groupRepo, groupID, payment.Currency)
		if err != nil {
			return nil, err
		}

		id := uuid.New().String()
		expenses = append(expenses, models.Expense{
			ID:           id,
			GroupID:      groupID,
			PaidByUserID: &payment.FromUserID,
			TotalAmount:  payment.Amount,
			Currency:     currency,
			Description:  fmt.Sprintf("Payment from %s to %s", names[payment.FromUserID], names[payment.ToUserID]),
			Type:         models.ExpenseTypeEqual,
			Category:     models.TransactionCategoryPayment,
			DateISO:      now,
			Date:         now.Format("2006-01-02"),
			Time:         now.Format("15:04"),
			Payers:       []models.ExpensePayer{{ID: uuid.New().String(), ExpenseID: id, UserID: payment.FromUserID, AmountPaid: payment.Amount}},
			Splits:       []models.ExpenseSplit{{ID: uuid.New().String(), ExpenseID: id, UserID: payment.ToUserID, Amount: payment.Amount}},
		})
	}

	err = s.db.WithTx(ctx, func(q database.Querier) error {
		txRepo := s.expenseRepo.WithTx(q)
		groupRepo := s.groupRepo.WithTx(q)
		if err := groupRepo.Lock(ctx, groupID); err != nil {
			return apperrors.DatabaseError("locking group", err)
		}
		var debts []models.Settlement
		var couples couples
		isFraction := func(e models.Expense) bool { return hasFraction(e.TotalAmount, e.Currency) }
		if mustBeOwed || payerNet != nil || slices.ContainsFunc(expenses, isFraction) {
			balances, err := txRepo.GetGroupMemberBalances(ctx, groupID)
			if err != nil {
				return apperrors.DatabaseError("getting group member balances", err)
			}
			if couples, err = loadCouples(ctx, groupRepo, groupID); err != nil {
				return err
			}
			// Old bills can have left someone with half a yen, and then it has to be possible to pay it.
			for _, e := range expenses {
				from, to := *e.PaidByUserID, e.Splits[0].UserID
				hasOld := slices.ContainsFunc([]string{from, to, couples.partnerOf(from), couples.partnerOf(to)}, func(id string) bool { return hasFraction(balances[id][e.Currency], e.Currency) })
				if isFraction(e) && !hasOld {
					return fractionError(e.Currency)
				}
			}
			debts = settlementsFor(couples.combine(balances, requesterID))
		}
		if !mustBeOwed {
			if payerNet != nil && math.Abs(netIn(debts, couples.standIn(payments[0].FromUserID, requesterID), expenses[0].Currency)-*payerNet) > BalanceThreshold {
				return apperrors.DebtsChanged()
			}
			// Someone can have joined as one of these people since the check above.
			for _, payment := range payments {
				for _, id := range []string{payment.FromUserID, payment.ToUserID} {
					if isHere, err := groupRepo.IsMember(ctx, groupID, id); err != nil {
						return apperrors.DatabaseError("checking member", err)
					} else if !isHere {
						return apperrors.NotGroupMember()
					}
				}
			}
		} else {
			// Either of a couple can pay, or be paid, for both.
			isSame := func(a, b string) bool { return couples.standIn(a, requesterID) == couples.standIn(b, requesterID) }
			for _, e := range expenses {
				i := slices.IndexFunc(debts, func(d models.Settlement) bool {
					return isSame(d.FromUserID, *e.PaidByUserID) && isSame(d.ToUserID, e.Splits[0].UserID) && d.Currency == e.Currency && e.TotalAmount < d.Amount+BalanceThreshold
				})
				if i < 0 {
					return apperrors.DebtsChanged()
				}
				debts[i].Amount -= e.TotalAmount
			}
		}
		for i := range expenses {
			if err := txRepo.Create(ctx, &expenses[i]); err != nil {
				return apperrors.DatabaseError("creating payment transaction", err)
			}
			if err := txRepo.CreatePayer(ctx, &expenses[i].Payers[0]); err != nil {
				return apperrors.DatabaseError("creating payment payer", err)
			}
			if err := txRepo.CreateSplit(ctx, &expenses[i].Splits[0]); err != nil {
				return apperrors.DatabaseError("creating payment split", err)
			}
			if err := recordChange(ctx, txRepo, "added", requesterID, &expenses[i], nil, versionOf(&expenses[i], expenses[i].Splits)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return expenses, nil
}
