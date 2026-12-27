package services

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"unwise-backend/models"

	"google.golang.org/genai"
)

type ReceiptService interface {
	ParseReceipt(ctx context.Context, imageData io.Reader) (*models.ReceiptParseResult, error)
	AssignItemsFromSpeech(ctx context.Context, audio []byte, mimeType string, items []models.ReceiptItemData, people []models.UserInfo, speakerID string) (map[int][]string, error)
}

type receiptService struct {
	gemini *Gemini
}

func NewReceiptService(gemini *Gemini) ReceiptService {
	return &receiptService{gemini: gemini}
}

func (s *receiptService) ParseReceipt(ctx context.Context, imageData io.Reader) (*models.ReceiptParseResult, error) {
	systemPrompt := `Extract all items and the financial summary from this receipt.

CRITICAL: Determine if the item prices shown INCLUDE tax or are PRE-TAX amounts:
- If (sum of item prices) ≈ Total: prices ALREADY INCLUDE tax → set "prices_include_tax": true
- If (sum of item prices) ≈ Subtotal (and Subtotal + Tax ≈ Total): prices are PRE-TAX → set "prices_include_tax": false
- If unsure, compare the sum of item prices to both subtotal and total to determine which is closer.

Pay special attention to Indian tax structures like CGST, SGST, GST, Service Charge, and CESS.

Return ONLY valid JSON in this format:
{
  "items": [{ "name": "string", "price": number }],
  "subtotal": number,
  "tax": number,
  "cgst": number,
  "sgst": number,
  "service_charge": number,
  "total": number,
  "prices_include_tax": boolean,
  "currency": "string"
}

Rules:
- "tax" should be the sum of all taxes (CGST + SGST + CESS, etc.) if listed separately.
- If any field is not on the receipt, set its value to 0.
- "prices_include_tax" is REQUIRED - analyze the receipt carefully to determine this.
- "currency" is the ISO 4217 code of the receipt, such as "THB". Use the symbol, language, address and tax names. If it is still unclear, set it to "".
- Do not include markdown formatting, code blocks, or additional text. Only return raw JSON.`

	imageBytes, err := io.ReadAll(imageData)
	if err != nil {
		return nil, fmt.Errorf("reading image data: %w", err)
	}

	mimeType := http.DetectContentType(imageBytes)
	if !strings.HasPrefix(mimeType, "image/") {
		// Go cannot detect HEIC, and Gemini rejects application/octet-stream.
		mimeType = "image/jpeg"
	}
	var result models.ReceiptParseResult
	if err := s.gemini.generate(ctx, GeminiModel, &result, genai.NewPartFromText(systemPrompt), genai.NewPartFromBytes(imageBytes, mimeType)); err != nil {
		log.Printf("[ReceiptService.ParseReceipt] Gemini API call failed: %v", err)
		return nil, err
	}
	result.Currency = normalizeCurrency(result.Currency)
	if _, ok := currencySymbols[result.Currency]; !ok {
		result.Currency = ""
	}
	return &result, nil
}
