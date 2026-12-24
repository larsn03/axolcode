// Package agentcore implements the agent session: message state, the
// model⇄tool loop, context estimation, compaction and event emission. The
// TUI talks to this package and nothing below it.
package agentcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/larsn03/axolcode/internal/backend"
	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/hooks"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/session"
	"github.com/larsn03/axolcode/internal/tool"
	"github.com/larsn03/axolcode/internal/tool/builtin"
)

// Event is one update during an agent turn.
type Event struct {
	Kind     EventKind
	Text     string
	Thinking string // full reasoning trace on EvAssistantEnd
	Name     string // tool name for tool events
	Preview  string // human readable tool action
	Call     *provider.ToolCall
	Result   *tool.Result

	Req       *PermissionRequest
	Reply     chan PermissionReply // for Req or Question
	Question  *Question
	TodosText string
}

// EventKind enumerates turn updates.
type EventKind string

const (
	EvDelta        EventKind = "delta"     // streaming text chunk
	EvThinking     EventKind = "thinking"  // streaming reasoning-trace chunk
	EvAssistantEnd EventKind = "assistant" // full assistant text ready
	EvToolStart    EventKind = "tool_start"
	EvToolEnd      EventKind = "tool_end"
	EvPermission   EventKind = "permission"
	EvQuestion     EventKind = "question"
	EvInfo         EventKind = "info"
	EvError        EventKind = "error"
	EvUsage        EventKind = "usage"
	EvCompact      EventKind = "compact"
)

// PermissionRequest is shown by the UI.
type PermissionRequest struct {
	Tool        string
	Preview     string
	Path        string
	Reason      string
	SuggestRule string
	Host        string
}

// PermissionReply is the user's answer.
type PermissionReply struct {
	Allow bool
	Rule  string // rule to persist, "" for none
}

// Question is an ask_user request.
type Question struct {
	Text    string
	Options []string
}

// Session is one conversation with one model over one backend.
type Session struct {
	ID  string
	Cfg *config.Config
	Be  backend.Backend
	Reg *tool.Registry

	// MCPServers lists configured-but-not-connected MCP servers so the
	// system prompt can advertise mcp_connect. Empty in auto-connect mode.
	MCPServers []string
	Hooks      *hooks.Runner
	Store      *session.Store // nil → no persistence

	mu        sync.Mutex
	prov      provider.Provider
	provName  string
	model     string
	modelSpec *config.ModelSpec
	msgs      []provider.Msg
	todos     []tool.Todo
	ctxUsed   int
	mode      string // permission mode override ("" = cfg)
	title     string
	envInfo   string // cached environment block

	// UI callbacks (nil → defaults: deny permissions, no answers).
	Ask  func(PermissionRequest) PermissionReply
	AskQ func(Question) string

	lastSystem string
	cancelMu   sync.Mutex
	cancel     context.CancelFunc
}

// New builds a session and registers tools.
func New(cfg *config.Config, be backend.Backend, store *session.Store, prov provider.Provider, provName, modelID string, spec *config.ModelSpec) (*Session, error) {
	s := &Session{
		ID:        session.NewID(),
		Cfg:       cfg,
		Be:        be,
		Store:     store,
		prov:      prov,
		provName:  provName,
		model:     modelID,
		modelSpec: spec,
		mode:      cfg.Permissions.Mode,
	}
	s.Hooks = hooks.New(cfg.Hooks)
	s.Reg = tool.NewRegistry(cfg, be, s)
	builtin.RegisterAll(s.Reg, s)
	if store != nil {
		h := &session.Header{
			ID: s.ID, Project: be.ProjectDir(), Model: provName + "/" + modelID,
			StartedAt: time.Now(),
		}
		if be.Remote() {
			h.Remote = be.Host()
		}
		if err := store.Append(&session.Record{Type: "session", Session: h}); err != nil {
			return nil, err
		}
	}
	s.envInfo = s.buildEnvInfo(context.Background())
	return s, nil
}

// ---- accessors ----

func (s *Session) ModelRef() string { return s.provName + "/" + s.model }
func (s *Session) Mode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}
func (s *Session) SetMode(m string) {
	s.mu.Lock()
	s.mode = m
	s.mu.Unlock()
}
func (s *Session) CtxUsed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctxUsed
}
func (s *Session) ContextWindow() int {
	if s.modelSpec != nil {
		return s.modelSpec.Context
	}
	return 8192
}
func (s *Session) Msgs() []provider.Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]provider.Msg(nil), s.msgs...)
}
func (s *Session) Todos() []tool.Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tool.Todo(nil), s.todos...)
}
func (s *Session) LastSystem() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSystem
}
func (s *Session) Title() string { return s.title }

// SupportsImages reports whether the current model accepts image inputs
// (config: inputs: [text, images]).
func (s *Session) SupportsImages() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.modelSpec != nil && s.modelSpec.SupportsImages()
}

// SetModel swaps the model mid-session.
func (s *Session) SetModel(prov provider.Provider, provName, modelID string, spec *config.ModelSpec) {
	s.mu.Lock()
	s.prov, s.provName, s.model, s.modelSpec = prov, provName, modelID, spec
	s.mu.Unlock()
	if s.Store != nil {
		_ = s.Store.Append(&session.Record{Type: "meta", Meta: &map[string]any{"model": provName + "/" + modelID}})
	}
}

// Finish closes the transcript (call on exit). A session that never said
// anything — opened, maybe looked at, quit — leaves no file behind.
func (s *Session) Finish() {
	if s.Store == nil {
		return
	}
	s.mu.Lock()
	empty := len(s.msgs) == 0
	s.mu.Unlock()
	path := s.Store.Path()
	_ = s.Store.Close()
	s.Store = nil
	if empty {
		_ = os.Remove(path)
	}
}

// InjectSkill appends a skill body as a user-delivered instruction block.
func (s *Session) InjectSkill(name, body string) {
	s.appendMsg(provider.Msg{Role: provider.RoleUser, Text: fmt.Sprintf("[skill:%s activated by user]\n%s", name, body)})
}

// Cancel interrupts the current turn after the next chunk/tool boundary.
func (s *Session) Cancel() {
	s.cancelMu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.cancelMu.Unlock()
}

// ---- tool.SessionState ----

func (s *Session) ProjectDir() string { return s.Be.ProjectDir() }

func (s *Session) SetTodos(items []tool.Todo) string {
	s.mu.Lock()
	s.todos = items
	s.mu.Unlock()
	if s.Store != nil {
		t := items
		_ = s.Store.Append(&session.Record{Type: "todos", Todos: &t})
	}
	return builtin.RenderTodos(items)
}

func (s *Session) AskUser(ctx context.Context, question string, options []string) string {
	if s.AskQ == nil {
		return ""
	}
	return s.AskQ(Question{Text: question, Options: options})
}

// ---- persistence of conversation ----

func (s *Session) appendMsg(m provider.Msg) {
	s.mu.Lock()
	s.msgs = append(s.msgs, m)
	s.mu.Unlock()
	if s.Store != nil {
		_ = s.Store.Message(m)
	}
}

func (s *Session) setTitle(text string) {
	if s.title != "" || s.Store == nil || text == "" {
		return
	}
	t := strings.TrimSpace(text)
	if i := strings.Index(t, "\n"); i > 0 {
		t = t[:i]
	}
	if len(t) > 60 {
		t = t[:57] + "…"
	}
	s.title = t
	_ = s.Store.Append(&session.Record{Type: "title", Title: &t})
}

// Replay reconstructs messages from transcript records.
func (s *Session) Replay(recs []session.Record) {
	for _, r := range recs {
		switch r.Type {
		case "message":
			if r.Msg != nil {
				s.mu.Lock()
				s.msgs = append(s.msgs, *r.Msg)
				s.mu.Unlock()
			}
		case "todos":
			if r.Todos != nil {
				s.mu.Lock()
				s.todos = *r.Todos
				s.mu.Unlock()
			}
		case "title":
			if r.Title != nil {
				s.title = *r.Title
			}
		}
	}
}

// ---- context estimation ----

func (s *Session) estimateLocked() int {
	n := len(s.lastSystem)
	for _, m := range s.msgs {
		n += len(m.Text)
		for _, tc := range m.Calls {
			n += 60 + len(tc.Name) + len(tc.Args)
		}
	}
	for _, sc := range s.Reg.Schemas() {
		n += 40 + len(sc.Name) + len(sc.Description)
	}
	return n / 4
}

// needsCompact reports whether auto-compaction should run before a request.
func (s *Session) needsCompact() bool {
	if !s.Cfg.Agent.AutoCompact || s.modelSpec == nil {
		return false
	}
	used := s.CtxUsed()
	pct := s.Cfg.Agent.CompactAtPercent
	if pct <= 0 || pct > 95 {
		pct = 85
	}
	return used*100 > s.ContextWindow()*pct
}

// ---- provider helpers ----

// NewProvider instantiates a provider client from config.
func NewProvider(p *config.Provider) provider.Provider {
	switch p.Type {
	case "anthropic":
		return provider.NewAnthropic(p.BaseURL, p.APIKeyResolved())
	default:
		return provider.NewOpenAI(p.BaseURL, p.APIKeyResolved())
	}
}

// smallModelProvider returns the provider configured for summaries.
func (s *Session) smallProvider() (provider.Provider, string, *config.ModelSpec) {
	ref := s.Cfg.SmallModel
	if ref == "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.prov, s.provName + "/" + s.model, s.modelSpec
	}
	p, spec, err := s.Cfg.LookupModel(ref)
	if err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.prov, s.provName + "/" + s.model, s.modelSpec
	}
	return NewProvider(p), ref, spec
}

func (s *Session) requestOptions(spec *config.ModelSpec) provider.Options {
	o := provider.Options{}
	if spec != nil {
		o.MaxTokens = spec.MaxOutput
		o.Reasoning = spec.ReasoningEffort
	}
	return o
}

// ---- environment info ----

func (s *Session) buildEnvInfo(ctx context.Context) string {
	host := "local machine"
	if s.Be.Remote() {
		host = "remote host " + s.Be.Host()
	}
	shell := "bash"
	if out, err := s.Be.Run(ctx, "", "echo $SHELL; uname -sr; pwd; git rev-parse --abbrev-ref HEAD 2>/dev/null; git log -1 --format=%h 2>/dev/null", 5*time.Second); err == nil {
		lines := strings.Split(strings.TrimSpace(out.Combined), "\n")
		if len(lines) >= 1 && lines[0] != "" {
			shell = filepath.Base(lines[0])
		}
		var extra []string
		if len(lines) >= 2 {
			extra = append(extra, "Platform: "+lines[1]+" ("+runtime.GOOS+"/"+s.archHint()+")")
		}
		extra = append(extra, "Today: "+time.Now().Format("2006-01-02 (Monday)"))
		if len(lines) >= 3 {
			extra = append(extra, "Working dir: "+lines[2])
		}
		if len(lines) >= 4 && lines[3] != "" {
			branch, commit := lines[3], ""
			if len(lines) >= 5 {
				commit = lines[4]
			}
			extra = append(extra, fmt.Sprintf("Git: branch %s @ %s", branch, commit))
		}
		if len(extra) > 0 {
			host += "\n" + strings.Join(extra, "\n")
		}
	}
	return fmt.Sprintf("Environment: running on the %s. Shell: %s. Go: %s/%s.\n%s",
		host, shell, runtime.GOOS, runtime.GOARCH, s.envReminder())
}

func (s *Session) archHint() string {
	out, err := s.Be.Run(context.Background(), "", "uname -m", 3*time.Second)
	if err == nil && strings.TrimSpace(out.Combined) != "" {
		return strings.TrimSpace(out.Combined)
	}
	return runtime.GOARCH
}

func (s *Session) envReminder() string {
	home, _ := os.UserHomeDir()
	return fmt.Sprintf("Date: %s. AxolCode home: %s/.axolcode", time.Now().Format("2006-01-02 (Monday)"), home)
}
