package handlers

import (
	"context"
	"net/http"

	"unwise-backend/models"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type BudgetHandlers struct {
	budgetService *services.BudgetService
}

func NewBudgetHandlers(budgetService *services.BudgetService) *BudgetHandlers {
	return &BudgetHandlers{budgetService: budgetService}
}

func (h *BudgetHandlers) member(r *http.Request) (string, error) {
	userID, err := getUserID(r)
	if err != nil {
		return "", err
	}
	return h.budgetService.GroupForMember(r.Context(), chi.URLParam(r, "groupID"), userID)
}

func (h *BudgetHandlers) RegisterRoutes(r chi.Router) {
	r.Get("/groups/{groupID}/budget", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.budgetService.Get(ctx, groupID)
	}))
	r.Put("/groups/{groupID}/budget", handle(h.member, func(ctx context.Context, groupID string, req models.Budget) (any, error) {
		return success, h.budgetService.Set(ctx, groupID, req)
	}))
	r.Delete("/groups/{groupID}/budget", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return success, h.budgetService.Clear(ctx, groupID)
	}))
}
