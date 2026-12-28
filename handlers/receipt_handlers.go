package handlers

import (
	"io"
	"log"
	"net/http"
	"time"

	apperrors "unwise-backend/errors"

	"github.com/google/uuid"
)

func (h *Handlers) ScanReceipt(w http.ResponseWriter, r *http.Request) {
	_, err := getUserID(r)
	if err != nil {
		log.Printf("[ScanReceipt] Failed to get user ID: %v", err)
		handleError(w, err)
		return
	}

	file, contentType, err := readPicture(r, "image")
	if err != nil {
		handleError(w, err)
		return
	}

	filename := uuid.New().String() + "_" + time.Now().Format("20060102_150405")
	imageURL, err := h.storageService.Upload(r.Context(), h.storageBucket, filename, file, contentType)
	if err != nil {
		log.Printf("[ScanReceipt] Failed to upload image: %v", err)
		handleError(w, apperrors.StorageError("uploading receipt image", err))
		return
	}

	file.Seek(0, io.SeekStart)
	result, err := h.receiptService.ParseReceipt(r.Context(), file)
	if err != nil {
		log.Printf("[ScanReceipt] Gemini parsing failed: %v", err)
		handleError(w, apperrors.AIServiceError(err))
		return
	}

	response := map[string]interface{}{
		"receipt_image_url": imageURL,
		"items":             result.Items,
		"adjustments":       result.Adjustments,
		"subtotal":          result.Subtotal,
		"tax":               result.Tax,
		"cgst":              result.CGST,
		"sgst":              result.SGST,
		"service_charge":    result.ServiceCharge,
		"total":             result.Total,
		"currency":          result.Currency,
		"place":             result.Place,
		"rounding":          result.Rounding,
		"unsure":            result.Unsure,
	}

	respondJSON(w, http.StatusOK, response)
}
