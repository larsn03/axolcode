package builtin

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/larsn03/axolcode/internal/mcp"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// MCPConnect dials a configured MCP server on demand and injects its tools
// into the live registry, so lazy setups (the default) pay no startup cost
// for servers a task never touches.
type MCPConnect struct {
	mgr *mcp.Manager
	reg *tool.Registry
}

func NewMCPConnect(mgr *mcp.Manager, reg *tool.Registry) *MCPConnect {
	return &MCPConnect{mgr: mgr, reg: reg}
}

func (t *MCPConnect) Name() string { return "mcp_connect" }

func (t *MCPConnect) Def() provider.ToolSchema {
	desc := "Connect to a configured MCP server and load its tools (they appear as mcp.<server>.<tool>). Idempotent. Available servers: " +
		strings.Join(t.mgr.Configured(), ", ") + "."
	return provider.ToolSchema{
		Name:        "mcp_connect",
		Description: desc,
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"server": map[string]any{"type": "string", "description": "configured MCP server name"},
			},
			"required": []string{"server"},
		},
	}
}

func (t *MCPConnect) Preview(req *tool.Request) string {
	return "mcp_connect " + tool.GetString(req.Input, "server")
}
func (t *MCPConnect) Mutating() bool                { return false }
func (t *MCPConnect) FilePath(*tool.Request) string { return "" }

func (t *MCPConnect) Execute(ctx context.Context, req *tool.Request) tool.Result {
	name := tool.GetString(req.Input, "server")
	if name == "" {
		return tool.ErrResult("server is required")
	}
	found := false
	for _, n := range t.mgr.Configured() {
		if n == name {
			found = true
			break
		}
	}
	if !found {
		return tool.ErrResult("server %q not configured — available: %s", name, strings.Join(t.mgr.Configured(), ", "))
	}
	if err := t.mgr.ConnectOne(ctx, name); err != nil {
		return tool.ErrResult("connect %s: %v", name, err)
	}
	var names []string
	for _, tt := range t.mgr.ToolsFor(name) {
		if _, ok := t.reg.Get(tt.Name()); !ok {
			t.reg.Add(tt)
		}
		names = append(names, tt.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return tool.Result{Data: "connected to " + name + " — it exposes no tools"}
	}
	return tool.Result{Data: fmt.Sprintf("connected to %s — %d tool(s) now available: %s", name, len(names), strings.Join(names, ", "))}
}

// RegisterMCP wires the MCP surface into a session registry: the
// mcp_connect helper plus, in auto-connect mode, every tool of every
// server that is already live.
func RegisterMCP(reg *tool.Registry, mgr *mcp.Manager) {
	if mgr == nil {
		return
	}
	reg.Add(NewMCPConnect(mgr, reg))
	for _, n := range mgr.ConnectedNames() {
		for _, t := range mgr.ToolsFor(n) {
			reg.Add(t)
		}
	}
}
