package handlers

import (
	"context"
	"net/http"

	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type CategoryHandlers struct {
	categoryService *services.CategoryService
}

func NewCategoryHandlers(categoryService *services.CategoryService) *CategoryHandlers {
	return &CategoryHandlers{categoryService: categoryService}
}

func (h *CategoryHandlers) RegisterRoutes(r chi.Router, addDue func(http.Handler) http.Handler) {
	r.Get("/groups/{groupID}/categories", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.categoryService.ByGroup(ctx, groupID, false)
	}))
	r.Post("/groups/{groupID}/categories", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.categoryService.ByGroup(ctx, groupID, true)
	}))
	r.Put("/expenses/{expenseID}/category", h.choose)
	r.With(addDue).Get("/spending", h.spending)
}

func (h *CategoryHandlers) member(r *http.Request) (string, error) {
	userID, err := getUserID(r)
	if err != nil {
		return "", err
	}
	return h.categoryService.GroupForMember(r.Context(), chi.URLParam(r, "groupID"), userID)
}

func (h *CategoryHandlers) choose(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		Category string `json:"category"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.categoryService.Choose(r.Context(), chi.URLParam(r, "expenseID"), userID, req.Category))
}

func (h *CategoryHandlers) spending(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	spending, err := h.categoryService.Spending(r.Context(), userID, r.URL.Query().Get("today"))
	respond(w, spending, err)
}
