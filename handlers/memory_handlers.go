package handlers

import (
	"context"
	"io"
	"net/http"

	apperrors "unwise-backend/errors"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
)

type MemoryHandlers struct {
	memoryService *services.MemoryService
}

func NewMemoryHandlers(memoryService *services.MemoryService) *MemoryHandlers {
	return &MemoryHandlers{memoryService: memoryService}
}

func (h *MemoryHandlers) RegisterRoutes(r chi.Router) {
	r.Get("/groups/{groupID}/memories", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.memoryService.ByGroup(ctx, groupID)
	}))
	r.Get("/groups/{groupID}/receipts", handle(h.member, func(ctx context.Context, groupID string, _ struct{}) (any, error) {
		return h.memoryService.Receipts(ctx, groupID)
	}))
	r.Put("/expenses/{expenseID}/memory", h.save)
	r.Post("/expenses/{expenseID}/photos", h.addPhoto)
	r.Delete("/expenses/{expenseID}/photos/{photoID}", h.deletePhoto)
}

func (h *MemoryHandlers) member(r *http.Request) (string, error) {
	userID, err := getUserID(r)
	if err != nil {
		return "", err
	}
	return h.memoryService.GroupForMember(r.Context(), chi.URLParam(r, "groupID"), userID)
}

func (h *MemoryHandlers) save(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	var req struct {
		// What is missing stays as it is.
		Place *string `json:"place"`
		Note  *string `json:"note"`
		// For a request that can arrive late: whatever is there already stays.
		OnlyFirst bool `json:"only_first"`
	}
	if err := decodeOptional(r, &req); err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.memoryService.Save(r.Context(), chi.URLParam(r, "expenseID"), userID, req.Place, req.Note, req.OnlyFirst))
}

func (h *MemoryHandlers) addPhoto(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*services.MaxPhotoSize+1<<20)
	var files [2][]byte
	for i, name := range []string{"photo", "small"} {
		file, _, err := r.FormFile(name)
		if err != nil {
			handleError(w, apperrors.MissingRequiredField("Photo"))
			return
		}
		files[i], err = io.ReadAll(io.LimitReader(file, services.MaxPhotoSize+1))
		file.Close()
		if err != nil {
			handleError(w, apperrors.InvalidRequest("The photo did not arrive in one piece. Please try again."))
			return
		}
	}
	respond(w, success, h.memoryService.AddPhoto(r.Context(), chi.URLParam(r, "expenseID"), userID, files[0], files[1]))
}

func (h *MemoryHandlers) deletePhoto(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	respond(w, success, h.memoryService.DeletePhoto(r.Context(), chi.URLParam(r, "expenseID"), userID, chi.URLParam(r, "photoID")))
}
