package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/mcp"
	"github.com/larsn03/axolcode/internal/searxng"
	"github.com/larsn03/axolcode/internal/tui"
)

func doctor(cmd *cobra.Command, _ []string) error {
	cfg, err := config.Load()
	if err != nil {
		fmt.Println("config: ", mark(false), err)
		return nil
	}
	fmt.Println("config: ", mark(true), cfg.Path())

	for _, name := range cfg.ProviderNames() {
		p := cfg.Providers[name]
		api := p.Type
		key := "none"
		if p.APIKeyResolved() != "" {
			key = "set"
		}
		fmt.Printf("provider %-12s %s %s · %s · key %s · %d model(s)\n",
			name, mark(reachable(p)), api, p.BaseURL, key, len(p.Models))
	}

	_, _, lkErr := cfg.LookupModel(cfg.Model)
	fmt.Println("model:   ", mark(lkErr == nil), cfg.Model)

	sx := cfg.Search.Searxng
	client := searxng.New(sx.BaseURL, sx.Categories, sx.Language, sx.SafeSearch,
		time.Duration(sx.TimeoutSeconds)*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Search(ctx, "axolotl regeneration", 1); err != nil {
		fmt.Printf("searxng:  %s %s — %v\n", mark(false), sx.BaseURL, err)
	} else {
		fmt.Printf("searxng:  %s %s (JSON api ok)\n", mark(true), sx.BaseURL)
	}

	// MCP: probe reachability only — sessions connect servers on demand.
	mgr := mcp.NewManager(cfg)
	if names := mgr.Configured(); len(names) > 0 {
		fmt.Println("mcp:      (probe only — the agent connects what a task needs)")
		for _, name := range names {
			n, err := mgr.Probe(context.Background(), name)
			if err != nil {
				fmt.Printf("  %s %-12s %v\n", mark(false), name, err)
			} else {
				fmt.Printf("  %s %-12s reachable, %d tool(s)\n", mark(true), name, n)
			}
		}
	}
	fmt.Println("sessions:", tui.SessionsDir())
	return nil
}

func reachable(p *config.Provider) bool {
	url := trim(p.BaseURL)
	if p.Type == "openai" {
		url += "/models"
	} else {
		url = trim(url, "/v1") + "/v1/models"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	if k := p.APIKeyResolved(); k != "" {
		if p.Type == "anthropic" {
			req.Header.Set("x-api-key", k)
			req.Header.Set("anthropic-version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+k)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}

func trim(s string, cuts ...string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	for _, c := range cuts {
		if len(s) >= len(c) && s[len(s)-len(c):] == c {
			s = s[:len(s)-len(c)]
		}
	}
	return s
}

func mark(ok bool) string {
	if ok {
		return "\x1b[32m✓\x1b[0m"
	}
	return "\x1b[31m✗\x1b[0m"
}
