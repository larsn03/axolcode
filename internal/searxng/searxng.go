// Package searxng is a small client for the SearXNG JSON API.
//
// The instance must enable JSON output (settings.yml → search.formats:
// [html, json]), otherwise requests return HTTP 403.
package searxng

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Result is one search hit.
type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Content string `json:"content"`
}

// Client queries a SearXNG instance.
type Client struct {
	BaseURL    string
	Categories string
	Language   string
	SafeSearch string
	HTTP       *http.Client
}

// New builds a client; baseURL may omit /search.
func New(baseURL, categories, language, safesearch string, timeout time.Duration) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		Categories: categories,
		Language:   language,
		SafeSearch: safesearch,
		HTTP:       &http.Client{Timeout: timeout},
	}
}

// Search returns up to maxResults hits.
func (c *Client) Search(ctx context.Context, query string, maxResults int) ([]Result, error) {
	if maxResults <= 0 {
		maxResults = 10
	}
	if maxResults > 50 {
		maxResults = 50
	}
	q := url.Values{}
	q.Set("q", query)
	q.Set("format", "json")
	q.Set("pageno", "1")
	if c.Categories != "" {
		q.Set("categories", c.Categories)
	}
	if c.Language != "" {
		q.Set("language", c.Language)
	}
	if c.SafeSearch != "" {
		q.Set("safesearch", safeSearchValue(c.SafeSearch))
	}
	endpoint := c.BaseURL + "/search?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AxolCode-search/1.0")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("searxng unreachable at %s: %w (is the instance running?)", c.BaseURL, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("searxng at %s refused JSON (HTTP 403): enable it in settings.yml under search.formats: [html, json] and restart the instance", c.BaseURL)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("searxng rate limit hit (HTTP 429) — wait a moment and search again")
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("searxng HTTP %d: %s", resp.StatusCode, firstLine(string(body)))
	}
	var payload struct {
		Results []Result `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("searxng returned non-JSON (HTTP 200): %s", firstLine(string(body)))
	}
	if len(payload.Results) > maxResults {
		payload.Results = payload.Results[:maxResults]
	}
	return payload.Results, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// safeSearchValue maps friendly words (and template defaults) to the
// numeric values SearXNG's JSON API accepts.
func safeSearchValue(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "0", "off", "none":
		return "0"
	case "1", "moderate":
		return "1"
	case "2", "strict":
		return "2"
	}
	return s
}
