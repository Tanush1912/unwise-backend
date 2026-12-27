package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (s *SupabaseStorage) apiURL() string {
	return strings.TrimSuffix(strings.TrimSuffix(s.baseURL, "/"), "/storage/v1") + "/storage/v1"
}

// SignURLs makes links to private files that stop working after a while. Files that do not exist
// are left out.
func (s *SupabaseStorage) SignURLs(ctx context.Context, bucket string, paths []string, lasts time.Duration) (map[string]string, error) {
	body, err := json.Marshal(map[string]any{"expiresIn": int(lasts.Seconds()), "paths": paths})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, s.apiURL()+"/object/sign/"+bucket, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.apiKey)
	req.Header.Set("apikey", s.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := executeRequest(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("signing links: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("signing links: status %d", resp.StatusCode)
	}
	var signed []struct {
		Path      string `json:"path"`
		SignedURL string `json:"signedURL"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&signed); err != nil {
		return nil, fmt.Errorf("reading signed links: %w", err)
	}
	urls := map[string]string{}
	for _, file := range signed {
		if file.SignedURL != "" {
			urls[file.Path] = strings.TrimSuffix(s.publicURL, "/") + "/storage/v1" + file.SignedURL
		}
	}
	return urls, nil
}
