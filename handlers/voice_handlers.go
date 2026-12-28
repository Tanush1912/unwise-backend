package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/services"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
)

const (
	maxVoiceBytes = 5 << 20
	maxVoiceItems = 200
)

// AssignItems works out who had which receipt items from a voice recording. The recording is
// sent to Gemini and never stored.
func (h *Handlers) AssignItems(w http.ResponseWriter, r *http.Request) {
	userID, err := getUserID(r)
	if err != nil {
		handleError(w, err)
		return
	}
	// Also checks that the user is a member.
	group, err := h.groupService.GetByID(r.Context(), chi.URLParam(r, "groupID"), userID)
	if err != nil {
		handleError(w, err)
		return
	}

	// The global size limit skips multipart requests.
	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceBytes)
	if err := r.ParseMultipartForm(maxVoiceBytes); err != nil {
		handleError(w, apperrors.InvalidRequest("The recording is too long."))
		return
	}
	var items []models.ReceiptItemData
	if err := json.Unmarshal([]byte(r.FormValue("items")), &items); err != nil || len(items) == 0 || len(items) > maxVoiceItems {
		handleError(w, apperrors.InvalidRequest("Invalid receipt items."))
		return
	}
	file, header, err := r.FormFile("audio")
	if err != nil {
		handleError(w, apperrors.MissingRequiredField("Recording"))
		return
	}
	defer file.Close()
	// Browsers add codecs, as in "audio/webm;codecs=opus", which Gemini does not expect.
	mimeType, _, _ := strings.Cut(header.Header.Get("Content-Type"), ";")
	if !strings.HasPrefix(mimeType, "audio/") {
		handleError(w, apperrors.InvalidRequest("The recording must be audio."))
		return
	}
	audio, err := io.ReadAll(file)
	if err != nil {
		handleError(w, apperrors.InvalidRequest("Could not read the recording."))
		return
	}

	people := make([]models.UserInfo, len(group.Members))
	for i, member := range group.Members {
		people[i] = models.UserInfo{ID: member.ID, Name: member.Name}
	}
	assignments, err := h.receiptService.AssignItemsFromSpeech(r.Context(), audio, mimeType, items, people, userID)
	if errors.Is(err, services.ErrNothingHeard) {
		handleError(w, apperrors.InvalidRequest("I didn't hear anything. Try again a bit closer to the phone."))
		return
	}
	if err != nil {
		zap.L().Error("Failed to assign items from speech", zap.Error(err))
		handleError(w, apperrors.AIServiceError(err))
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"assignments": assignments})
}
