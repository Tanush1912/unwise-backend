package services

import (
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
		io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"{\"items\":[{\"name\":\"Dosa\",\"price\":120}],\"total\":126}","thoughtSignature":"c2ln"}]}}]}`)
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
