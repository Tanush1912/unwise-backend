package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"unwise-backend/database"
	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"

	"go.uber.org/zap"
)

type UserService interface {
	DeleteAccount(ctx context.Context, userID string) error
	EnsureUser(ctx context.Context, userID, email, name string) (*models.User, error)
	UpdateAvatar(ctx context.Context, userID, avatarURL string) (*models.User, error)
	GetUser(ctx context.Context, userID string) (*models.User, error)
	GetClaimablePlaceholders(ctx context.Context, userID string) ([]models.User, error)
	ClaimPlaceholder(ctx context.Context, requesterID, placeholderID, targetUserID string) error
}

type userService struct {
	db             *database.DB
	userRepo       repository.UserRepository
	expenseRepo    repository.ExpenseRepository
	supabaseURL    string
	serviceRoleKey string
}

func NewUserService(userRepo repository.UserRepository, expenseRepo repository.ExpenseRepository, db *database.DB, supabaseURL, serviceRoleKey string) UserService {
	return &userService{
		db:             db,
		userRepo:       userRepo,
		expenseRepo:    expenseRepo,
		supabaseURL:    supabaseURL,
		serviceRoleKey: serviceRoleKey,
	}
}

func (s *userService) GetUser(ctx context.Context, userID string) (*models.User, error) {
	zap.L().Debug("Getting user", zap.String("user_id", userID))
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		if apperrors.IsNotFoundError(err) {
			zap.L().Debug("User not found", zap.String("user_id", userID))
			return nil, apperrors.UserNotFound()
		}
		zap.L().Error("Failed to get user", zap.String("user_id", userID), zap.Error(err))
		return nil, apperrors.DatabaseError("getting user", err)
	}
	return user, nil
}

func (s *userService) UpdateAvatar(ctx context.Context, userID, avatarURL string) (*models.User, error) {
	zap.L().Info("Updating user avatar", zap.String("user_id", userID), zap.String("avatar_url", avatarURL))
	if err := s.userRepo.UpdateAvatarURL(ctx, userID, avatarURL); err != nil {
		zap.L().Error("Failed to update user avatar in DB", zap.String("user_id", userID), zap.Error(err))
		return nil, apperrors.DatabaseError("updating user avatar", err)
	}

	if s.supabaseURL != "" && s.serviceRoleKey != "" {
		go func() {
			err := s.updateSupabaseMetadata(userID, avatarURL)
			if err != nil {
				zap.L().Error("Failed to update Supabase metadata", zap.String("user_id", userID), zap.Error(err))
			} else {
				zap.L().Info("Successfully updated Supabase metadata", zap.String("user_id", userID))
			}
		}()
	}

	return s.userRepo.GetByID(ctx, userID)
}

func (s *userService) updateSupabaseMetadata(userID, avatarURL string) error {
	url := fmt.Sprintf("%s/auth/v1/admin/users/%s", strings.TrimSuffix(s.supabaseURL, "/"), userID)

	data := map[string]interface{}{
		"user_metadata": map[string]interface{}{
			"avatar_url": avatarURL,
		},
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("PUT", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.serviceRoleKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("supabase admin api returned status %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

func (s *userService) DeleteAccount(ctx context.Context, userID string) error {
	zap.L().Info("Attempting account deletion", zap.String("user_id", userID))
	totalBalances, oweBalances, owedBalances, err := s.expenseRepo.GetUserTotalBalance(ctx, userID)
	if err != nil {
		zap.L().Error("Failed to check user balance before deletion", zap.String("user_id", userID), zap.Error(err))
		return apperrors.DatabaseError("checking user balance before deletion", err)
	}

	hasBalance := len(totalBalances) > 0 || len(oweBalances) > 0 || len(owedBalances) > 0
	if hasBalance {
		zap.L().Warn("Account deletion rejected: active balance",
			zap.String("user_id", userID),
			zap.Int("num_currencies_with_balance", len(totalBalances)))
		return apperrors.CannotDeleteAccountWithBalance()
	}

	if err := s.db.WithTx(ctx, func(q database.Querier) error { return s.userRepo.WithTx(q).Anonymize(ctx, userID) }); err != nil {
		zap.L().Error("Failed to delete user record", zap.String("user_id", userID), zap.Error(err))
		return apperrors.DatabaseError("deleting user account", err)
	}

	zap.L().Info("Account deleted successfully", zap.String("user_id", userID))
	return nil
}

func (s *userService) EnsureUser(ctx context.Context, userID, email, name string) (*models.User, error) {
	zap.L().Debug("Ensuring user record exists", zap.String("user_id", userID))
	user, err := s.userRepo.GetByID(ctx, userID)
	// A deleted account has no email. Signing in again brings it back under the current name.
	if err == nil && user.Email != "" {
		return user, nil
	}

	zap.L().Info("User record not found, creating new record", zap.String("user_id", userID))
	newUser := &models.User{
		ID:    userID,
		Email: email,
		// Some sign-ins give the address as the name.
		Name: publicName(strings.TrimSpace(name)),
	}
	if newUser.Name == "" {
		newUser.Name = publicName(email)
	}

	if err := s.userRepo.Create(ctx, newUser); err != nil {
		// A new app asks several things at once, and one of the others can have been first.
		if user, err := s.userRepo.GetByID(ctx, userID); err == nil && user.Email != "" {
			return user, nil
		}
		zap.L().Error("Failed to create user record", zap.String("user_id", userID), zap.Error(err))
		return nil, apperrors.DatabaseError("creating user record", err)
	}

	zap.L().Info("User record created successfully", zap.String("user_id", userID))
	return newUser, nil
}

func (s *userService) GetClaimablePlaceholders(ctx context.Context, userID string) ([]models.User, error) {
	zap.L().Debug("Getting claimable placeholders", zap.String("user_id", userID))

	placeholders, err := s.userRepo.GetUnclaimedPlaceholders(ctx, userID)
	if err != nil {
		zap.L().Error("Failed to get unclaimed placeholders", zap.Error(err))
		return nil, apperrors.DatabaseError("getting unclaimed placeholders", err)
	}

	zap.L().Debug("Found claimable placeholders", zap.Int("count", len(placeholders)))
	return placeholders, nil
}

// ClaimPlaceholder moves a placeholder's expenses to a real member. People claim for
// themselves, or assign it to someone else in the group.
func (s *userService) ClaimPlaceholder(ctx context.Context, requesterID, placeholderID, targetUserID string) error {
	return s.db.WithTx(ctx, func(q database.Querier) error {
		claimed, err := s.userRepo.WithTx(q).ClaimPlaceholder(ctx, placeholderID, targetUserID, requesterID)
		if err != nil {
			return apperrors.DatabaseError("claiming placeholder", err)
		}
		if !claimed {
			return apperrors.InvalidRequest("This placeholder was already claimed, or is not in a group you share.")
		}
		return nil
	})
}
