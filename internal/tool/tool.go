// Package tool defines the tool contract, the registry, and permission
// decisions. Tools run against a backend and never assume a local filesystem.
package tool

import (
	"context"
	"fmt"
	"strings"

	"github.com/larsn03/axolcode/internal/backend"
	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
)

// Request is one tool invocation from the model.
type Request struct {
	ID    string
	Name  string
	Input map[string]any
}

// Result is what the model gets back.
type Result struct {
	Data    string
	IsError bool
}

// ErrResult builds an error result.
func ErrResult(format string, a ...any) Result {
	return Result{Data: fmt.Sprintf(format, a...), IsError: true}
}

// Tool is implemented by every callable tool.
type Tool interface {
	Name() string
	Def() provider.ToolSchema

	// Preview renders a human-readable summary for the permission prompt.
	Preview(req *Request) string
	// Mutating reports whether the tool changes state (denied in plan mode).
	Mutating() bool
	// FilePath returns the primary affected path (for rules/prompts) or "".
	FilePath(req *Request) string

	Execute(ctx context.Context, req *Request) Result
}

// SessionState exposes session-scoped state to tools that need it (todo,
// ask_user).
type SessionState interface {
	SetTodos(items []Todo) string
	AskUser(ctx context.Context, question string, options []string) string
	ProjectDir() string
}

// Todo is one plan item.
type Todo struct {
	Content string `json:"content"`
	Status  string `json:"status"` // pending | in_progress | complete | cancelled
}

// Registry holds the active tools in stable order.
type Registry struct {
	cfg   *config.Config
	be    backend.Backend
	state SessionState
	order []string
	tools map[string]Tool
}

func NewRegistry(cfg *config.Config, be backend.Backend, state SessionState) *Registry {
	return &Registry{cfg: cfg, be: be, state: state, tools: map[string]Tool{}}
}

func (r *Registry) Cfg() *config.Config          { return r.cfg }
func (r *Registry) Backend() backend.Backend     { return r.be }
func (r *Registry) State() SessionState          { return r.state }

func (r *Registry) Add(t Tool) {
	if _, ok := r.tools[t.Name()]; !ok {
		r.order = append(r.order, t.Name())
	}
	r.tools[t.Name()] = t
}

func (r *Registry) Remove(name string) {
	if _, ok := r.tools[name]; !ok {
		return
	}
	delete(r.tools, name)
	for i, n := range r.order {
		if n == name {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
}

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) Names() []string { return append([]string(nil), r.order...) }

func (r *Registry) Schemas() []provider.ToolSchema {
	var out []provider.ToolSchema
	for _, n := range r.order {
		out = append(out, r.tools[n].Def())
	}
	return out
}

// ---- input helpers ----

func GetString(in map[string]any, key string) string {
	if v, ok := in[key].(string); ok {
		return v
	}
	return ""
}

func GetStringDefault(in map[string]any, key, def string) string {
	if v := GetString(in, key); v != "" {
		return v
	}
	return def
}

func GetInt(in map[string]any, key string, def int) int {
	switch v := in[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return def
}

func GetBool(in map[string]any, key string) bool {
	v, _ := in[key].(bool)
	return v
}

func GetStringSlice(in map[string]any, key string) []string {
	v, _ := in[key].([]any)
	var out []string
	for _, e := range v {
		if s, ok := e.(string); ok {
			out = append(out, s)
		} else if m, ok := e.(map[string]any); ok {
			_ = m
		}
	}
	return out
}

func GetMaps(in map[string]any, key string) []map[string]any {
	v, _ := in[key].([]any)
	var out []map[string]any
	for _, e := range v {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// Cap truncates long output keeping head and tail with a marker.
func Cap(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	head := max * 60 / 100
	tail := max - head
	return s[:head] +
		fmt.Sprintf("\n\n[... middle %d characters truncated — %d total ...]\n\n", len(s)-max, len(s)) +
		s[len(s)-tail:]
}

// FirstLine returns a compact single-line preview of s.
func FirstLine(s string, max int) string {
	s = strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}
