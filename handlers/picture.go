package handlers

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	apperrors "unwise-backend/errors"
)

const badPicture = "This picture is too large, or not a photo. Use a JPEG, PNG, WebP or GIF up to 10MB."

// readPicture goes by what is in the file. What the sender says about it can be anything, and a web
// page in our store would open under our name.
func readPicture(r *http.Request, field string) (*bytes.Reader, string, error) {
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		return nil, "", apperrors.InvalidRequest(badPicture)
	}
	defer r.MultipartForm.RemoveAll()
	file, _, err := r.FormFile(field)
	if err != nil {
		return nil, "", apperrors.MissingRequiredField("Picture")
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, "", apperrors.InvalidRequest(badPicture)
	}
	switch contentType := http.DetectContentType(data); contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return bytes.NewReader(data), contentType, nil
	}
	return nil, "", apperrors.InvalidRequest(badPicture)
}

// ownReceipt drops addresses of other websites, which would see everyone who opens the bill.
func (h *Handlers) ownReceipt(r *http.Request, address *string) *string {
	store, err := h.storageService.GetURL(r.Context(), h.storageBucket, "")
	if err != nil || address == nil || !strings.HasPrefix(*address, store) {
		return nil
	}
	return address
}

// plainCell keeps a spreadsheet from running a name or description as a formula.
func plainCell(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r\n", rune(text[0])) {
		return "'" + text
	}
	return text
}
