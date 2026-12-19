// Package aiclient is the Go backend's client for the Python AI service.
//
// It implements the Go <-> Python contract documented in proto/README.md.
// Phase 0 exercises only the /v1/ping endpoint (the cross-service smoke call);
// Phase 4 adds the analysis endpoints.
package aiclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/business-lens/business-lens/internal/logging"
)

// Client talks to the Python AI service over HTTP/JSON.
type Client struct {
	baseURL string
	http    *http.Client
}

// New returns a Client for the AI service at baseURL.
func New(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: 10 * time.Second},
	}
}

// PingResult is the response from the AI service health/ping endpoint.
type PingResult struct {
	Service string `json:"service"`
	Status  string `json:"status"`
	Model   string `json:"model"`
	Mode    string `json:"mode"` // "live" | "stub"
}

// Ping calls the AI service /v1/ping endpoint. This is the Phase 0
// cross-service smoke call that proves the Go <-> Python contract works.
func (c *Client) Ping(ctx context.Context) (PingResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/ping", nil)
	if err != nil {
		return PingResult{}, fmt.Errorf("aiclient: build request: %w", err)
	}
	if cid := logging.CorrelationID(ctx); cid != "" {
		req.Header.Set("X-Correlation-ID", cid)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return PingResult{}, fmt.Errorf("aiclient: call ai service: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PingResult{}, fmt.Errorf("aiclient: ai service returned status %d", resp.StatusCode)
	}

	var out PingResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return PingResult{}, fmt.Errorf("aiclient: decode response: %w", err)
	}
	return out, nil
}
