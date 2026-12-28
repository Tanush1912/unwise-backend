package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"google.golang.org/genai"
)

// Google retires Gemini models about a year after release; check
// https://ai.google.dev/gemini-api/docs/deprecations when AI calls start returning 404.
const (
	// The cheapest model that reads receipts reliably.
	GeminiModel = "gemini-3.5-flash-lite"
	// For speech and reasoning. Flash-Lite garbles Tamil and loses track of "the rest is mine".
	GeminiSmartModel = "gemini-3.6-flash"
)

type Gemini struct {
	client *genai.Client
}

func NewGemini(apiKey string) (*Gemini, error) {
	client, err := genai.NewClient(context.Background(), &genai.ClientConfig{APIKey: apiKey, Backend: genai.BackendGeminiAPI})
	if err != nil {
		return nil, fmt.Errorf("creating gemini client: %w", err)
	}
	return &Gemini{client: client}, nil
}

// generate asks for JSON and decodes it into result. Now and then the answer is something else, mostly for a
// recording without words, and then it asks once more.
func (g *Gemini) generate(ctx context.Context, model string, result any, parts ...*genai.Part) error {
	var problem error
	for range 2 {
		resp, err := g.client.Models.GenerateContent(ctx, model, []*genai.Content{{Role: genai.RoleUser, Parts: parts}}, &genai.GenerateContentConfig{
			ResponseMIMEType: "application/json",
			ThinkingConfig:   &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelLow},
		})
		if err != nil {
			return fmt.Errorf("generating content: %w", err)
		}
		// Text skips the model's thoughts and is empty when nothing was returned.
		if problem = json.Unmarshal([]byte(resp.Text()), result); problem == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: %w", errNotJSON, problem)
}

var errNotJSON = errors.New("parsing gemini response")
