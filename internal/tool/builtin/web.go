package builtin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/searxng"
	"github.com/larsn03/axolcode/internal/tool"
)

// WebSearch queries a self-hosted SearXNG instance.
type WebSearch struct {
	cfg *config.Config
}

func NewWebSearch(cfg *config.Config) *WebSearch { return &WebSearch{cfg: cfg} }

func (t *WebSearch) Name() string { return "web_search" }

func (t *WebSearch) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "web_search",
		Description: fmt.Sprintf("Search the web via the user's self-hosted SearXNG (%s). Returns numbered title/URL/snippet results. Current facts: prefer this over model memory.", t.cfg.Search.Searxng.BaseURL),
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":       map[string]any{"type": "string"},
				"max_results": map[string]any{"type": "integer", "description": fmt.Sprintf("Default %d (from config search.max_results)", t.cfg.Search.MaxResults)},
			},
			"required": []string{"query"},
		},
	}
}

func (t *WebSearch) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "query"), 100)
}
func (t *WebSearch) Mutating() bool                { return false }
func (t *WebSearch) FilePath(*tool.Request) string { return "" }

func (t *WebSearch) Execute(ctx context.Context, req *tool.Request) tool.Result {
	query := tool.GetString(req.Input, "query")
	if query == "" {
		return tool.ErrResult("query is required")
	}
	max := tool.GetInt(req.Input, "max_results", t.cfg.Search.MaxResults)
	to := time.Duration(t.cfg.Search.Searxng.TimeoutSeconds) * time.Second
	if to <= 0 {
		to = 10 * time.Second
	}
	c := searxng.New(t.cfg.Search.Searxng.BaseURL, t.cfg.Search.Searxng.Categories,
		t.cfg.Search.Searxng.Language, t.cfg.Search.Searxng.SafeSearch, to)
	results, err := c.Search(ctx, query, max)
	if err != nil {
		return tool.ErrResult("%v", err)
	}
	if len(results) == 0 {
		return tool.Result{Data: "No results."}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Web results for %q (SearXNG, %d hits):\n\n", query, len(results))
	for i, r := range results {
		fmt.Fprintf(&sb, "[%d] %s\n    %s\n", i+1, strings.TrimSpace(r.Title), r.URL)
		if sn := strings.TrimSpace(r.Content); sn != "" {
			fmt.Fprintf(&sb, "    %s\n", tool.Cap(sn, 300))
		}
		sb.WriteString("\n")
	}
	return tool.Result{Data: tool.Cap(sb.String(), 20000)}
}

// WebFetch downloads a URL and converts HTML to readable text.
type WebFetch struct {
	cfg *config.Config
}

func NewWebFetch(cfg *config.Config) *WebFetch { return &WebFetch{cfg: cfg} }

func (t *WebFetch) Name() string { return "web_fetch" }

func (t *WebFetch) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "web_fetch",
		Description: "Fetch a URL and return readable text (HTML is converted to markdown-ish plain text). Follows redirects. Use after web_search to read a promising result.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url":       map[string]any{"type": "string"},
				"max_chars": map[string]any{"type": "integer", "description": "Truncate output (default from config)"},
			},
			"required": []string{"url"},
		},
	}
}

func (t *WebFetch) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "url"), 100)
}
func (t *WebFetch) Mutating() bool                { return false }
func (t *WebFetch) FilePath(*tool.Request) string { return "" }

var (
	reComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reTag     = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	reBlank   = regexp.MustCompile(`\n{3,}`)
	reTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

var reBlockTags = []string{"script", "style", "noscript", "svg", "iframe"}

var reBlockCompiled = func() []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, tag := range reBlockTags {
		re, err := regexp.Compile(`(?is)<` + tag + `[^>]*>.*?</` + tag + `>`)
		if err == nil {
			out = append(out, re)
		}
	}
	return out
}()

func (t *WebFetch) Execute(ctx context.Context, req *tool.Request) tool.Result {
	raw := tool.GetString(req.Input, "url")
	if raw == "" {
		return tool.ErrResult("url is required")
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}
	maxChars := tool.GetInt(req.Input, "max_chars", t.cfg.Fetch.MaxChars)

	client := &http.Client{Timeout: 30 * time.Second}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return tool.ErrResult("%v", err)
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0")
	httpReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := client.Do(httpReq)
	if err != nil {
		return tool.ErrResult("fetch failed: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return tool.ErrResult("read failed: %v", err)
	}
	ct := resp.Header.Get("Content-Type")
	var sb strings.Builder
	fmt.Fprintf(&sb, "URL: %s (HTTP %d", resp.Request.URL.String(), resp.StatusCode)
	if resp.Request.URL.String() != raw {
		fmt.Fprintf(&sb, ", redirected")
	}
	fmt.Fprintf(&sb, ")\nContent-Type: %s\n\n", ct)
	if resp.StatusCode >= 400 {
		return tool.Result{Data: tool.Cap(sb.String()+string(body[:min(len(body), 2000)]), maxChars+2000), IsError: true}
	}
	text := string(body)
	if strings.Contains(ct, "html") {
		text = HTMLToText(text)
	}
	sb.WriteString(tool.Cap(text, maxChars))
	return tool.Result{Data: sb.String()}
}

// HTMLToText strips markup and keeps readable text with crude structure.
func HTMLToText(html string) string {
	s := reComment.ReplaceAllString(html, "")
	for _, re := range reBlockCompiled {
		s = re.ReplaceAllString(s, "")
	}
	// light structure: headings and list items get markers
	s = regexp.MustCompile(`(?i)<h([1-6])[^>]*>`).ReplaceAllString(s, "\n\n$1. ")
	s = strings.NewReplacer(
		"</p>", "\n\n", "<br>", "\n", "<br/>", "\n", "<br />", "\n",
		"</li>", "\n", "<li>", "- ", "</tr>", "\n", "</h1>", "\n\n", "</h2>", "\n\n",
	).Replace(s)
	s = reTag.ReplaceAllString(s, "")
	s = decodeEntities(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(strings.TrimSpace(l), " ")
	}
	s = strings.Join(lines, "\n")
	s = reBlank.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

var entityReplacer = strings.NewReplacer(
	"&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'",
	"&apos;", "'", "&nbsp;", " ", "&mdash;", "—", "&ndash;", "–",
	"&hellip;", "…", "&copy;", "©", "&rarr;", "->", "&larr;", "<-",
)

func decodeEntities(s string) string {
	s = entityReplacer.Replace(s)
	// numeric entities
	for {
		i := strings.Index(s, "&#")
		if i < 0 {
			break
		}
		end := strings.Index(s[i:], ";")
		if end < 0 {
			break
		}
		body := s[i+2 : i+end]
		base := 10
		if strings.HasPrefix(body, "x") || strings.HasPrefix(body, "X") {
			body, base = body[1:], 16
		}
		n, err := strconv.ParseInt(body, base, 32)
		if err != nil || n <= 0 || n >= 0x110000 {
			break
		}
		s = s[:i] + string(rune(n)) + s[i+end+1:]
	}
	return s
}
