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

	"github.com/google/generative-ai-go/genai"
	"google.golang.org/api/option"
)

func TestParseReceiptSendsImageToCurrentModel(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nreceipt")
	var path, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		// Gemini 3 adds thoughtSignature, which this SDK does not know about.
		io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"{\"items\":[{\"name\":\"Dosa\",\"price\":120}],\"total\":126}","thoughtSignature":"c2ln"}]}}]}`)
	}))
	defer server.Close()

	client, err := genai.NewClient(context.Background(), option.WithAPIKey("test"), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	result, err := (&receiptService{client: client}).ParseReceipt(context.Background(), bytes.NewReader(png))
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
