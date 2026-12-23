package mcp

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// Manager owns the connected MCP servers and their registry adapters.
type Manager struct {
	mu      sync.Mutex
	clients map[string]*Client
	Errors  map[string]string // server name → connection error
}

// ConnectAll connects every enabled MCP server; failures are collected, not
// fatal.
func ConnectAll(ctx context.Context, cfg *config.Config) *Manager {
	m := &Manager{clients: map[string]*Client{}, Errors: map[string]string{}}
	for name, s := range cfg.MCP.Servers {
		if s == nil || s.Disabled {
			continue
		}
		s.Name = name
		cmd := config.ExpandHome(s.Command)
		var args []string
		for _, a := range s.Args {
			args = append(args, config.ExpandHome(a))
		}
		env := map[string]string{}
		for k, v := range s.Env {
			env[k] = config.ExpandHome(v)
		}
		c, err := Connect(ctx, name, s.Type, cmd, args, env, s.URL, s.Headers)
		if err != nil {
			m.Errors[name] = err.Error()
			continue
		}
		m.clients[name] = c
	}
	return m
}

// Names lists connected servers with tool counts.
func (m *Manager) Names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for n := range m.clients {
		out = append(out, n)
	}
	return out
}

// Tools returns registry-ready wrappers for every connected server's tools.
func (m *Manager) Tools() []tool.Tool {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []tool.Tool
	for name, c := range m.clients {
		for _, td := range c.Tools {
			out = append(out, &mcpTool{mgr: m, server: name, client: c, def: td})
		}
	}
	return out
}

func (m *Manager) client(name string) (*Client, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.clients[name]
	return c, ok
}

// Close shuts every server down.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.clients {
		c.Close()
	}
	m.clients = map[string]*Client{}
}

// mcpTool adapts one remote tool to the local registry.
type mcpTool struct {
	mgr    *Manager
	server string
	client *Client
	def    ToolDef
}

func (t *mcpTool) Name() string {
	return sanitize("mcp." + t.server + "." + t.def.Name)
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '_' || r == '-':
			b.WriteRune('_')
		}
	}
	out := b.String()
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

func (t *mcpTool) Def() provider.ToolSchema {
	params := t.def.InputSchema
	if params == nil {
		params = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	desc := t.def.Description
	if desc == "" {
		desc = "MCP tool from server " + t.server
	}
	return provider.ToolSchema{
		Name:        t.Name(),
		Description: "[MCP server " + t.server + "] " + desc,
		Params:      params,
	}
}

func (t *mcpTool) Preview(req *tool.Request) string {
	return tool.FirstLine(fmt.Sprintf("%v", req.Input), 100)
}

// Mutating: remote tools are opaque, so they always need approval outside
// yolo/allow-rule.
func (t *mcpTool) Mutating() bool                { return true }
func (t *mcpTool) FilePath(*tool.Request) string { return "" }

func (t *mcpTool) Execute(ctx context.Context, req *tool.Request) tool.Result {
	c, ok := t.mgr.client(t.server)
	if !ok {
		return tool.ErrResult("mcp server %q is no longer connected", t.server)
	}
	text, isErr, err := c.CallTool(ctx, t.def.Name, req.Input)
	if err != nil {
		return tool.ErrResult("mcp %s.%s: %v", t.server, t.def.Name, err)
	}
	if text == "" {
		text = "(empty result)"
	}
	return tool.Result{Data: text, IsError: isErr}
}

var _ = fmt.Sprint
