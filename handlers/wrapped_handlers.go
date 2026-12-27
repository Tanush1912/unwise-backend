package handlers

import (
	"encoding/json"
	"net/http"

	apperrors "unwise-backend/errors"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type WrappedHandlers struct {
	wrappedService *services.WrappedService
}

func NewWrappedHandlers(wrappedService *services.WrappedService) *WrappedHandlers {
	return &WrappedHandlers{wrappedService: wrappedService}
}

func (h *WrappedHandlers) Get(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	query := r.URL.Query()
	if query.Has("offer") {
		wrapped, err := h.wrappedService.GetOffer(r.Context(), chi.URLParam(r, "groupID"), userID)
		respond(w, wrapped, err)
		return
	}
	wrapped, err := h.wrappedService.Get(r.Context(), chi.URLParam(r, "groupID"), userID, query.Get("from"), query.Get("to"))
	if err != nil {
		handleError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, wrapped)
}

func (h *WrappedHandlers) Show(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	err = h.wrappedService.Show(r.Context(), chi.URLParam(r, "groupID"), userID, req.From, req.To)
	respond(w, map[string]bool{"success": true}, err)
}

func (h *WrappedHandlers) AnswerTrip(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		IsOver *bool `json:"is_over"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.IsOver == nil {
		handleError(w, apperrors.InvalidRequest("Say whether the trip is over."))
		return
	}
	if err := h.wrappedService.AnswerTrip(r.Context(), chi.URLParam(r, "groupID"), userID, *req.IsOver); err != nil {
		handleError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]bool{"success": true})
}
