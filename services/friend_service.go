package services

import (
	"context"
	"math"
	"strings"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"go.uber.org/zap"
)

type FriendService interface {
	AddFriend(ctx context.Context, userID, who string) error
	GetFriendsWithBalances(ctx context.Context, userID string) ([]models.FriendWithBalance, error)
	RemoveFriend(ctx context.Context, userID, friendID string) error
	SearchPotentialFriends(ctx context.Context, userID, query string) ([]models.Person, error)
}

type friendService struct {
	friendRepo        repository.FriendRepository
	userRepo          repository.UserRepository
	groupRepo         repository.GroupRepository
	expenseRepo       repository.ExpenseRepository
	settlementService SettlementService
}

func NewFriendService(friendRepo repository.FriendRepository, userRepo repository.UserRepository, groupRepo repository.GroupRepository, expenseRepo repository.ExpenseRepository, settlementService SettlementService) FriendService {
	return &friendService{
		friendRepo:        friendRepo,
		userRepo:          userRepo,
		groupRepo:         groupRepo,
		expenseRepo:       expenseRepo,
		settlementService: settlementService,
	}
}

func (s *friendService) SearchPotentialFriends(ctx context.Context, userID, query string) ([]models.Person, error) {
	if query == "" {
		return []models.Person{}, nil
	}
	users, err := s.userRepo.Search(ctx, userID, query)
	if err != nil {
		zap.L().Error("Failed to search potential friends", zap.Error(err))
		return nil, apperrors.DatabaseError("searching users", err)
	}
	people := []models.Person{}
	for _, user := range users {
		person := personOf(user)
		if strings.Contains(query, "@") {
			// Found by an address that they typed, so maybe not someone they know yet.
			person.Email = strings.TrimSpace(query)
		}
		people = append(people, person)
	}
	return people, nil
}

func (s *friendService) AddFriend(ctx context.Context, userID, who string) error {
	friendUser, err := findPerson(ctx, s.userRepo, userID, who)
	if err != nil {
		return err
	}
	if friendUser.ID == userID {
		zap.L().Warn("User tried to add themselves as friend", zap.String("user_id", userID))
		return apperrors.CannotAddSelf("add as a friend")
	}

	if err := s.friendRepo.Add(ctx, userID, friendUser.ID); err != nil {
		if apperrors.IsDuplicateError(err) {
			zap.L().Debug("Users are already friends", zap.String("user_id", userID), zap.String("friend_id", friendUser.ID))
			return apperrors.AlreadyFriends()
		}
		zap.L().Error("Failed to add friend mapping", zap.String("user_id", userID), zap.String("friend_id", friendUser.ID), zap.Error(err))
		return apperrors.DatabaseError("adding friend", err)
	}
	zap.L().Info("Friend added successfully", zap.String("user_id", userID), zap.String("friend_id", friendUser.ID))
	return nil
}

func (s *friendService) RemoveFriend(ctx context.Context, userID, friendID string) error {
	zap.L().Info("Removing friend", zap.String("user_id", userID), zap.String("friend_id", friendID))
	if err := s.friendRepo.Remove(ctx, userID, friendID); err != nil {
		zap.L().Error("Failed to remove friend mapping", zap.String("user_id", userID), zap.String("friend_id", friendID), zap.Error(err))
		return apperrors.DatabaseError("removing friend", err)
	}
	zap.L().Info("Friend removed successfully", zap.String("user_id", userID), zap.String("friend_id", friendID))
	return nil
}

func personOf(user models.User) models.Person {
	return models.Person{UserInfo: models.UserInfo{ID: user.ID, Name: publicName(user.Name), AvatarURL: user.AvatarURL}, Email: user.ID}
}

func (s *friendService) GetFriendsWithBalances(ctx context.Context, userID string) ([]models.FriendWithBalance, error) {
	zap.L().Debug("Getting friends with balances", zap.String("user_id", userID))
	friends, err := s.friendRepo.List(ctx, userID)
	if err != nil {
		zap.L().Error("Failed to list friends", zap.String("user_id", userID), zap.Error(err))
		return nil, apperrors.DatabaseError("listing friends", err)
	}

	if len(friends) == 0 {
		return []models.FriendWithBalance{}, nil
	}

	friendSet := make(map[string]bool)
	for _, f := range friends {
		friendSet[f.ID] = true
	}

	userGroups, err := s.groupRepo.GetByUserID(ctx, userID)
	if err != nil {
		zap.L().Error("Failed to get user groups for friend balance calculation", zap.String("user_id", userID), zap.Error(err))
		return nil, apperrors.DatabaseError("getting user groups", err)
	}

	pairwiseBalances := make(map[string]map[string]map[string]float64)

	for _, group := range userGroups {
		settlements, err := s.settlementService.CalculateSettlements(ctx, group.ID, userID)
		if err != nil {
			zap.L().Warn("Failed to calculate settlements for group", zap.String("group_id", group.ID), zap.Error(err))
			continue
		}

		couples, err := loadCouples(ctx, s.groupRepo, group.ID)
		if err != nil {
			return nil, err
		}
		// A couple appears as one of the two. If only the other one is a friend, it is about them.
		friendOf := func(id string) string {
			if partner := couples.partnerOf(id); id != userID && !friendSet[id] && friendSet[partner] {
				return partner
			}
			return id
		}
		for _, settlement := range settlements {
			settlement.FromUserID, settlement.ToUserID = friendOf(settlement.FromUserID), friendOf(settlement.ToUserID)
			if settlement.ToUserID == userID && friendSet[settlement.FromUserID] {
				friendID := settlement.FromUserID
				if pairwiseBalances[friendID] == nil {
					pairwiseBalances[friendID] = make(map[string]map[string]float64)
				}
				if pairwiseBalances[friendID][group.ID] == nil {
					pairwiseBalances[friendID][group.ID] = make(map[string]float64)
				}
				pairwiseBalances[friendID][group.ID][settlement.Currency] += settlement.Amount
			}
			if settlement.FromUserID == userID && friendSet[settlement.ToUserID] {
				friendID := settlement.ToUserID
				if pairwiseBalances[friendID] == nil {
					pairwiseBalances[friendID] = make(map[string]map[string]float64)
				}
				if pairwiseBalances[friendID][group.ID] == nil {
					pairwiseBalances[friendID][group.ID] = make(map[string]float64)
				}
				pairwiseBalances[friendID][group.ID][settlement.Currency] -= settlement.Amount
			}
		}
	}

	results := make([]models.FriendWithBalance, 0, len(friends))

	for _, friend := range friends {
		friendGroupBalances := pairwiseBalances[friend.ID]
		commonGroups := make([]models.DashboardGroup, 0)
		groupBalances := make([]models.FriendGroupBalance, 0)

		currencyTotals := make(map[string]float64)

		for _, group := range userGroups {
			isMember := false
			for _, m := range group.Members {
				if m.ID == friend.ID {
					isMember = true
					break
				}
			}

			if isMember {
				commonGroups = append(commonGroups, models.DashboardGroup{
					ID:        group.ID,
					Name:      group.Name,
					AvatarURL: group.AvatarURL,
					Currency:  group.DefaultCurrency,
				})

				if groupCurrencyBalances, exists := friendGroupBalances[group.ID]; exists {
					for currency, balance := range groupCurrencyBalances {
						groupBalances = append(groupBalances, models.FriendGroupBalance{
							GroupID:   group.ID,
							GroupName: group.Name,
							Currency:  currency,
							Amount:    math.Round(balance*RoundingFactor) / RoundingFactor,
						})
						currencyTotals[currency] += balance
					}
				}
			}
		}

		balances := make([]models.CurrencyAmount, 0)
		var legacyNetBalance float64
		for currency, amount := range currencyTotals {
			roundedAmount := math.Round(amount*RoundingFactor) / RoundingFactor
			if math.Abs(roundedAmount) > BalanceThreshold {
				balances = append(balances, models.CurrencyAmount{
					Currency: currency,
					Amount:   roundedAmount,
				})
			}
			if currency == "INR" {
				legacyNetBalance = roundedAmount
			}
		}

		results = append(results, models.FriendWithBalance{
			Person:        personOf(friend),
			NetBalance:    legacyNetBalance,
			Balances:      balances,
			Groups:        commonGroups,
			GroupBalances: groupBalances,
		})
	}

	return results, nil
}
