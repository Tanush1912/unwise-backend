package handlers

import (
	"context"
	"net/http"

	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type RecurringHandlers struct {
	recurringService *services.RecurringService
	// groupByCode finds the group behind a link.
	groupByCode func(ctx context.Context, code string) (string, error)
}

func NewRecurringHandlers(recurringService *services.RecurringService, groupByCode func(ctx context.Context, code string) (string, error)) *RecurringHandlers {
	return &RecurringHandlers{recurringService: recurringService, groupByCode: groupByCode}
}

// AddDue adds repeated bills whose day has come before anyone looks at the group. Without a group
// in the address it does so for all groups of the user.
func (h *RecurringHandlers) AddDue(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if groupID := chi.URLParam(r, "groupID"); groupID != "" {
			h.recurringService.AddDue(r.Context(), groupID, "")
		} else if code := chi.URLParam(r, "code"); code != "" {
			// A wrong code is for the page itself to complain about.
			if groupID, err := h.groupByCode(r.Context(), code); err == nil {
				h.recurringService.AddDue(r.Context(), groupID, "")
			}
		} else if userID, err := getUserID(r); err == nil {
			h.recurringService.AddDue(r.Context(), "", userID)
		}
		next.ServeHTTP(w, r)
	})
}

func (h *RecurringHandlers) RegisterRoutes(r chi.Router) {
	r.Get("/groups/{groupID}/recurring", h.list)
	r.Post("/expenses/{expenseID}/repeat", h.repeat)
	r.Put("/recurring/{id}", h.change)
	r.Delete("/recurring/{id}", h.stop)
}

func (h *RecurringHandlers) list(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	bills, err := h.recurringService.List(r.Context(), chi.URLParam(r, "groupID"), userID)
	respond(w, bills, err)
}

func (h *RecurringHandlers) repeat(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		Every    string `json:"every"`
		TimeZone string `json:"time_zone"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.recurringService.Repeat(r.Context(), chi.URLParam(r, "expenseID"), userID, req.Every, req.TimeZone))
}

func (h *RecurringHandlers) change(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		ExpenseID string `json:"expense_id"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.recurringService.Change(r.Context(), chi.URLParam(r, "id"), userID, req.ExpenseID))
}

func (h *RecurringHandlers) stop(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.recurringService.Stop(r.Context(), chi.URLParam(r, "id"), userID))
}
