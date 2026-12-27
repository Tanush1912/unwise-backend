package services

import (
	"unwise-backend/models"

	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/genai"
)

func fakeGemini(t *testing.T, url string) *Gemini {
	t.Helper()
	client, err := genai.NewClient(context.Background(), &genai.ClientConfig{APIKey: "test", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: url}})
	if err != nil {
		t.Fatal(err)
	}
	return &Gemini{client: client}
}

func TestParseReceiptSendsImageToCurrentModel(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nreceipt")
	var path, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"{\"items\":[{\"name\":\"Dosa\",\"price\":120}],\"tax\":6,\"total\":126}","thoughtSignature":"c2ln"}]}}]}`)
	}))
	defer server.Close()

	result, err := NewReceiptService(fakeGemini(t, server.URL)).ParseReceipt(context.Background(), bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, "/models/"+GeminiModel+":generateContent") {
		t.Errorf("unexpected model path %q", path)
	}
	if !strings.Contains(body, `"image/png"`) || !strings.Contains(body, base64.StdEncoding.EncodeToString(png)) {
		t.Errorf("image not sent as PNG: %s", body)
	}
	if len(result.Items) != 1 || result.Items[0].Name != "Dosa" || result.Total != 126 {
		t.Errorf("unexpected result %+v", result)
	}
}

func TestExplainsTotal(t *testing.T) {
	items := []models.ReceiptItemData{{Name: "Dosa", Price: 2000}, {Name: "Tea", Price: 235}}
	gst := []models.Adjustment{{Kind: "tax", Name: "GST", Amount: 111.75}}
	for _, tt := range []struct {
		name string
		scan models.ReceiptParseResult
		want bool
	}{
		{"tax on top", models.ReceiptParseResult{Items: items, Adjustments: gst, Subtotal: 2235, Total: 2347, Currency: "INR"}, true},
		{"the subtotal taken for the total", models.ReceiptParseResult{Items: items, Adjustments: gst, Subtotal: 2235, Total: 2235}, false},
		{"prices with tax, and the bill says so", models.ReceiptParseResult{Items: items, Adjustments: gst, Subtotal: 2123.25, Total: 2235}, true},
		{"cents of tax missing", models.ReceiptParseResult{Items: []models.ReceiptItemData{{Name: "Tea", Price: 10}}, Adjustments: []models.Adjustment{{Kind: "tax", Amount: 0.8}}, Subtotal: 10, Total: 10, Currency: "USD"}, false},
		{"rounded down without a word", models.ReceiptParseResult{Items: []models.ReceiptItemData{{Name: "Tea", Price: 10.4}}, Total: 10, Currency: "INR"}, true},
		{"rounded, and the bill says so", models.ReceiptParseResult{Items: []models.ReceiptItemData{{Name: "Tea", Price: 10.8}}, Total: 10, Rounding: -0.8, Currency: "USD"}, true},
		{"no tax at all", models.ReceiptParseResult{Items: items, Total: 2235}, true},
		{"an item is missing", models.ReceiptParseResult{Items: items[:1], Total: 2235}, false},
		{"no total", models.ReceiptParseResult{Items: items}, false},
		{"discount and service", models.ReceiptParseResult{Items: items, Total: 2135, Adjustments: []models.Adjustment{{Kind: "discount", Amount: 200}, {Kind: "charge", Amount: 100}}}, true},
	} {
		if got := explainsTotal(&tt.scan); got != tt.want {
			t.Errorf("%s: got %v", tt.name, got)
		}
	}
}
