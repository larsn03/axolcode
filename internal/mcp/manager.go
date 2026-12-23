package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// Manager owns the MCP servers: which are configured, which are connected,
// and the registry adapters for connected ones. With lazy_load (the
// default) nothing is connected at startup — the agent calls mcp_connect
// when it actually needs a server.
type Manager struct {
	mu      sync.Mutex
	cfg     *config.Config
	clients map[string]*Client
	Errors  map[string]string // server name → last connection error
}

// NewManager records the configured servers without dialing any of them.
func NewManager(cfg *config.Config) *Manager {
	return &Manager{cfg: cfg, clients: map[string]*Client{}, Errors: map[string]string{}}
}

// ConnectAll dials every enabled server; failures are collected, not fatal.
// Used by auto-connect mode and by doctor probes.
func ConnectAll(ctx context.Context, cfg *config.Config) *Manager {
	m := NewManager(cfg)
	for name := range cfg.MCP.Servers {
		if err := m.ConnectOne(ctx, name); err != nil {
			continue // recorded in Errors
		}
	}
	return m
}

// server returns the sanitized (tilde-expanded) config for one server.
func (m *Manager) server(name string) (*MCPServerView, error) {
	s, ok := m.cfg.MCP.Servers[name]
	if !ok || s == nil {
		return nil, fmt.Errorf("mcp server %q is not configured", name)
	}
	if s.Disabled {
		return nil, fmt.Errorf("mcp server %q is disabled", name)
	}
	v := &MCPServerView{Name: name, Type: s.Type, URL: s.URL, Headers: s.Headers}
	v.Command = config.ExpandHome(s.Command)
	for _, a := range s.Args {
		v.Args = append(v.Args, config.ExpandHome(a))
	}
	v.Env = map[string]string{}
	for k, val := range s.Env {
		v.Env[k] = config.ExpandHome(val)
	}
	if v.Type == "" {
		v.Type = "stdio"
	}
	return v, nil
}

type MCPServerView struct {
	Name    string
	Type    string
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
}

// ConnectOne dials a single configured server (idempotent).
func (m *Manager) ConnectOne(ctx context.Context, name string) error {
	m.mu.Lock()
	_, ok := m.clients[name]
	m.mu.Unlock()
	if ok {
		return nil
	}
	v, err := m.server(name)
	if err != nil {
		return err
	}
	c, err := Connect(ctx, v.Name, v.Type, v.Command, v.Args, v.Env, v.URL, v.Headers)
	m.mu.Lock()
	if err != nil {
		m.Errors[name] = err.Error()
		m.mu.Unlock()
		return err
	}
	m.clients[name] = c
	delete(m.Errors, name)
	m.mu.Unlock()
	return nil
}

// Probe connects, counts tools, and disconnects again — doctor's check.
func (m *Manager) Probe(ctx context.Context, name string) (int, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	v, err := m.server(name)
	if err != nil {
		return 0, err
	}
	c, err := Connect(cctx, v.Name, v.Type, v.Command, v.Args, v.Env, v.URL, v.Headers)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	return len(c.Tools), nil
}

// Configured lists enabled server names, sorted.
func (m *Manager) Configured() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for name, s := range m.cfg.MCP.Servers {
		if s == nil || s.Disabled {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Connected lists connected server names with tool counts: "name (N tools)".
func (m *Manager) Connected() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for name, c := range m.clients {
		out = append(out, fmt.Sprintf("%s (%d tools)", name, len(c.Tools)))
	}
	sort.Strings(out)
	return out
}

// connectedNames is the bare list.
func (m *Manager) ConnectedNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for name := range m.clients {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// IsConnected reports whether a server is live.
func (m *Manager) IsConnected(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.clients[name]
	return ok
}

// ToolsFor returns registry-ready wrappers for one connected server.
func (m *Manager) ToolsFor(name string) []tool.Tool {
	m.mu.Lock()
	c, ok := m.clients[name]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	var out []tool.Tool
	for _, td := range c.Tools {
		out = append(out, &mcpTool{mgr: m, server: name, client: c, def: td})
	}
	return out
}

// Tools returns wrappers for every connected server's tools.
func (m *Manager) Tools() []tool.Tool {
	var out []tool.Tool
	for _, n := range m.ConnectedNames() {
		out = append(out, m.ToolsFor(n)...)
	}
	return out
}

// Names lists connected servers with tool counts (banner & /mcp display).
func (m *Manager) Names() []string { return m.Connected() }

func (m *Manager) client(name string) (*Client, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.clients[name]
	return c, ok
}

// Close shuts every connected server down.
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
