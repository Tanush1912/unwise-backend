package handlers

import (
	"net/http"

	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type TeaHandlers struct {
	teaService *services.TeaService
}

func NewTeaHandlers(teaService *services.TeaService) *TeaHandlers {
	return &TeaHandlers{teaService: teaService}
}

func (h *TeaHandlers) GetAwards(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	awards, err := h.teaService.GetAwards(r.Context(), chi.URLParam(r, "groupID"), userID)
	if err != nil {
		handleError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, awards)
}

func (h *TeaHandlers) Roast(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	roast, err := h.teaService.Roast(r.Context(), chi.URLParam(r, "groupID"), userID)
	if err != nil {
		handleError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"roast": roast})
}
