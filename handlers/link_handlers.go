package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type LinkHandlers struct {
	linkService *services.LinkService
}

func NewLinkHandlers(linkService *services.LinkService) *LinkHandlers {
	return &LinkHandlers{linkService: linkService}
}

// RegisterPublicRoutes must stay outside the authenticated routes: the code is the key.
func (h *LinkHandlers) RegisterPublicRoutes(r chi.Router, addDue func(http.Handler) http.Handler) {
	r.With(addDue).Get("/groups/{code}", h.getSharedGroup)
	r.Post("/groups/{code}/suggestions", h.suggest)
	r.Post("/groups/{code}/bills/{expenseID}/claim", h.claim)
	r.Get("/friends/{code}", h.getSharedProfile)
}

func (h *LinkHandlers) RegisterRoutes(r chi.Router) {
	r.Post("/groups/{groupID}/link", h.groupCode)
	r.Put("/groups/{groupID}/link", h.setHidesBills)
	r.Get("/groups/{groupID}/suggestions", h.getSuggestions)
	r.Delete("/groups/{groupID}/suggestions/{suggestionID}", h.deleteSuggestion)
	r.Get("/groups/{groupID}/claims", h.getClaims)
	r.Delete("/groups/{groupID}/claims/{expenseID}/{guestID}", h.deleteClaim)
	r.Post("/user/link", h.friendCode)
	r.Post("/links/groups/{code}/join", h.joinGroup)
	r.Post("/links/friends/{code}", h.addFriend)
}

// decodeOptional allows an empty body.
func decodeOptional(r *http.Request, target any) error {
	if err := json.NewDecoder(r.Body).Decode(target); err != nil && !errors.Is(err, io.EOF) {
		return apperrors.InvalidRequest("Invalid request body. Please provide valid JSON.")
	}
	return nil
}

func respond(w http.ResponseWriter, body any, err error) {
	if err != nil {
		handleError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, body)
}

func (h *LinkHandlers) getSharedGroup(w http.ResponseWriter, r *http.Request) {
	group, err := h.linkService.SharedGroup(r.Context(), chi.URLParam(r, "code"))
	respond(w, group, err)
}

func (h *LinkHandlers) getSharedProfile(w http.ResponseWriter, r *http.Request) {
	profile, err := h.linkService.SharedProfile(r.Context(), chi.URLParam(r, "code"))
	respond(w, profile, err)
}

func (h *LinkHandlers) suggest(w http.ResponseWriter, r *http.Request) {
	var suggestion models.Suggestion
	if err := decodeOptional(r, &suggestion); err != nil {
		handleError(w, err)
		return
	}
	err := h.linkService.Suggest(r.Context(), chi.URLParam(r, "code"), suggestion)
	respond(w, map[string]bool{"success": true}, err)
}

func (h *LinkHandlers) claim(w http.ResponseWriter, r *http.Request) {
	var claim models.ItemClaim
	if err := decodeOptional(r, &claim); err != nil {
		handleError(w, err)
		return
	}
	claim.ExpenseID = chi.URLParam(r, "expenseID")
	respond(w, map[string]bool{"success": true}, h.linkService.Claim(r.Context(), chi.URLParam(r, "code"), claim))
}

func (h *LinkHandlers) getClaims(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	claims, err := h.linkService.Claims(r.Context(), chi.URLParam(r, "groupID"), userID)
	respond(w, claims, err)
}

func (h *LinkHandlers) deleteClaim(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	sentAt, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("sent"))
	if err != nil {
		handleError(w, apperrors.InvalidRequest("Say which one."))
		return
	}
	claim := models.ItemClaim{ExpenseID: chi.URLParam(r, "expenseID"), UserID: chi.URLParam(r, "guestID"), SentAt: sentAt}
	err = h.linkService.DeleteClaim(r.Context(), chi.URLParam(r, "groupID"), userID, claim)
	respond(w, map[string]bool{"success": true}, err)
}

func (h *LinkHandlers) getSuggestions(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	suggestions, err := h.linkService.Suggestions(r.Context(), chi.URLParam(r, "groupID"), userID)
	respond(w, suggestions, err)
}

func (h *LinkHandlers) deleteSuggestion(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	err = h.linkService.DeleteSuggestion(r.Context(), chi.URLParam(r, "groupID"), userID, chi.URLParam(r, "suggestionID"))
	respond(w, map[string]bool{"success": true}, err)
}

type linkRequest struct {
	Reset bool `json:"reset"`
}

func (h *LinkHandlers) groupCode(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req linkRequest
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	groupID := chi.URLParam(r, "groupID")
	code, err := h.linkService.GroupCode(r.Context(), groupID, userID, req.Reset)
	if err != nil {
		handleError(w, err)
		return
	}
	hides, err := h.linkService.HidesBills(r.Context(), groupID)
	respond(w, map[string]any{"code": code, "hides_bills": hides}, err)
}

func (h *LinkHandlers) setHidesBills(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		HidesBills *bool `json:"hides_bills"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	if req.HidesBills == nil {
		handleError(w, apperrors.MissingRequiredField("hides_bills"))
		return
	}
	respond(w, success, h.linkService.SetHidesBills(r.Context(), chi.URLParam(r, "groupID"), userID, *req.HidesBills))
}

func (h *LinkHandlers) friendCode(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req linkRequest
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	code, err := h.linkService.FriendCode(r.Context(), userID, req.Reset)
	respond(w, map[string]string{"code": code}, err)
}

func (h *LinkHandlers) joinGroup(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	email, err := getUserEmail(r)
	if err != nil {
		handleError(w, err)
		return
	}
	name, _ := getUserName(r)
	var req struct {
		GuestID string `json:"guest_id"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	groupID, err := h.linkService.JoinGroup(r.Context(), chi.URLParam(r, "code"), userID, email, name, req.GuestID)
	respond(w, map[string]string{"group_id": groupID}, err)
}

func (h *LinkHandlers) addFriend(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	email, err := getUserEmail(r)
	if err != nil {
		handleError(w, err)
		return
	}
	name, _ := getUserName(r)
	friend, err := h.linkService.AddFriend(r.Context(), chi.URLParam(r, "code"), userID, email, name)
	respond(w, friend, err)
}
