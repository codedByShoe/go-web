package inertia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultSSRURL is the default endpoint for an Inertia Node SSR server.
	DefaultSSRURL = "http://127.0.0.1:13714/render"
	// DefaultSSRTimeout is the default timeout used by the SSR HTTP client.
	DefaultSSRTimeout = 30 * time.Second
)

// SSR holds the pre-rendered head tags and body markup returned by an
// Inertia Server-Side Rendering service.
type SSR struct {
	Head []string `json:"head"`
	Body string   `json:"body"`
}

// HeadHTML returns the concatenated head tags as template.HTML.
func (s *SSR) HeadHTML() template.HTML {
	if s == nil {
		return ""
	}
	return template.HTML(strings.Join(s.Head, "\n"))
}

// BodyHTML returns the pre-rendered body markup as template.HTML.
func (s *SSR) BodyHTML() template.HTML {
	if s == nil {
		return ""
	}
	return template.HTML(s.Body)
}

func renderSSR(ctx context.Context, ssrURL string, client *http.Client, page *Page) (*SSR, error) {
	payload, err := json.Marshal(page)
	if err != nil {
		return nil, fmt.Errorf("inertia: marshal ssr page: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ssrURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("inertia: build ssr request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("inertia: ssr request failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("inertia: read ssr response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("inertia: ssr returned status %d", resp.StatusCode)
	}

	var ssrResp SSR
	if err := json.Unmarshal(body, &ssrResp); err != nil {
		return nil, fmt.Errorf("inertia: decode ssr response: %w", err)
	}

	return &ssrResp, nil
}
