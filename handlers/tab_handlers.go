package handlers

import (
	"context"
	"net/http"

	"unwise-backend/models"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type TabHandlers struct {
	tabService *services.TabService
}

func NewTabHandlers(tabService *services.TabService) *TabHandlers {
	return &TabHandlers{tabService: tabService}
}

// groupFinder works out which group a request may use.
type groupFinder func(r *http.Request) (groupID string, err error)

func (h *TabHandlers) member(r *http.Request) (string, error) {
	userID, err := getUserID(r)
	if err != nil {
		return "", err
	}
	return h.tabService.GroupForMember(r.Context(), chi.URLParam(r, "groupID"), userID)
}

func (h *TabHandlers) code(r *http.Request) (string, error) {
	return h.tabService.GroupForCode(r.Context(), chi.URLParam(r, "code"))
}

// RegisterPublicRoutes lets people with the group's link count along without signing in.
func (h *TabHandlers) RegisterPublicRoutes(r chi.Router) {
	h.registerShared(r, "/groups/{code}/tab", h.code)
}

func (h *TabHandlers) RegisterRoutes(r chi.Router) {
	h.registerShared(r, "/groups/{groupID}/tab", h.member)
	r.Post("/groups/{groupID}/tab", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.tabService.Open(ctx, groupID)
	}))
	r.Post("/groups/{groupID}/tab/close", handle(h.member, func(ctx context.Context, groupID string, req struct {
		ID string `json:"id"`
	}) (any, error) {
		return success, h.tabService.Close(ctx, groupID, req.ID)
	}))
}

// RegisterAIRoutes belongs behind the stricter limit for requests that cost money.
func (h *TabHandlers) RegisterAIRoutes(r chi.Router) {
	r.Post("/groups/{groupID}/tab/match", handle(h.member, func(ctx context.Context, groupID string, req struct {
		Items []models.ReceiptItemData `json:"items"`
	}) (any, error) {
		return h.tabService.Match(ctx, groupID, req.Items)
	}))
}

var success = map[string]bool{"success": true}

type tapRequest struct {
	ID      string   `json:"id"`
	TileID  string   `json:"tile_id"`
	UserIDs []string `json:"user_ids"`
}

func (h *TabHandlers) registerShared(r chi.Router, path string, find groupFinder) {
	r.Get(path, handle(find, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.tabService.Get(ctx, groupID)
	}))
	r.Post(path+"/taps", handle(find, func(ctx context.Context, groupID string, req tapRequest) (any, error) {
		return success, h.tabService.Tap(ctx, groupID, req.ID, req.TileID, req.UserIDs)
	}))
	r.Post(path+"/untap", handle(find, func(ctx context.Context, groupID string, req tapRequest) (any, error) {
		return success, h.tabService.Untap(ctx, groupID, req.ID, req.TileID, req.UserIDs)
	}))
	r.Post(path+"/tiles", handle(find, func(ctx context.Context, groupID string, req struct {
		models.TabTile
		UserIDs []string `json:"user_ids"`
	}) (any, error) {
		id, err := h.tabService.AddTile(ctx, groupID, req.TabTile, req.UserIDs)
		return map[string]any{"success": true, "id": id}, err
	}))
}

// handle finds the group, reads the body and answers with what run returns.
func handle[T any](find groupFinder, run func(ctx context.Context, groupID string, req T) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		groupID, err := find(r)
		if err != nil {
			handleError(w, err)
			return
		}
		var req T
		if err := decodeOptional(r, &req); err != nil {
			handleError(w, err)
			return
		}
		body, err := run(r.Context(), groupID, req)
		respond(w, body, err)
	}
}
