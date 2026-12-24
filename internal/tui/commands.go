package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/larsn03/axolcode/internal/agentcore"
	"github.com/larsn03/axolcode/internal/skill"
	"github.com/larsn03/axolcode/internal/tool"
)

type cmdEntry struct {
	name string // "/model [ref]" — args after the first space
	desc string
	ins  string // value tab inserts; empty = name up to the first space
}

// slashCmds feeds both /help and the inline autocompletion.
var slashCmds = []cmdEntry{
	{"/help", "show commands & keys", ""},
	{"/model [ref]", "list or set model", "/model "},
	{"/mode [name]", "manual · accept_edits · plan · yolo", "/mode "},
	{"/skill:", "load a skill bundle (pick a skill name)", ""},
	{"/skills", "list discovered skills", ""},
	{"/resume", "pick a previous session to continue", ""},
	{"/compact [focus]", "summarize older context now", ""},
	{"/context", "where the context window is spent", ""},
	{"/mcp", "MCP server status", ""},
	{"/todos", "current todo list", ""},
	{"/clear", "fresh transcript (same session)", ""},
	{"/new", "start a brand-new session", ""},
	{"/version", "build info", ""},
	{"/exit", "quit (or ctrl+c)", ""},
}

// modeOrder and modeDesc back both /mode and its autocompletion.
var modeOrder = []string{"manual", "accept_edits", "plan", "yolo"}

var modeDesc = map[string]string{
	"manual":       "ask before each mutation",
	"accept_edits": "auto-approve file edits, ask for bash",
	"plan":         "read-only mode — perfect for planning",
	"yolo":         "act first, no prompts (deny rules still apply)",
}

// baseName strips the argument part: "/model [ref]" → "/model".
func (e cmdEntry) baseName() string {
	if i := strings.IndexByte(e.name, ' '); i > 0 {
		return e.name[:i]
	}
	return e.name
}

// handleCommand runs built-in slash commands. Returns handled=false for
// plain prompts.
func (a *App) handleCommand(text string) (bool, tea.Cmd) {
	if !strings.HasPrefix(text, "/") {
		return false, nil
	}
	cmd, rest, _ := strings.Cut(text, " ")
	rest = strings.TrimSpace(rest)

	switch strings.ToLower(cmd) {
	case "/help":
		a.addSection(helpText)
	case "/exit", "/quit", "/q":
		a.quitting = true
		return true, tea.Quit
	case "/clear":
		a.sections = nil
		a.addSection(Splash(a.cfg, a.w))
	case "/new":
		a.cmdNew()
	case "/version":
		a.addSection(StyleInfo.Render(fmt.Sprintf("AxolCode %s · linux/amd64", Version)))
	case "/model":
		a.cmdModel(rest)
	case "/mode":
		a.cmdMode(rest)
	case "/context":
		a.cmdContext()
	case "/compact":
		a.cmdCompact(rest)
	case "/resume":
		a.openPicker()
	case "/mcp":
		a.cmdMCP()
	case "/skills":
		a.cmdSkills()
	case "/todos":
		a.addSection(todosText(a.sess.Todos()))
	default:
		if strings.HasPrefix(cmd, "/skill:") {
			return true, a.cmdSkill(strings.TrimPrefix(cmd, "/skill:"), rest)
		}
		a.addSection(StyleErr.Render("unknown command " + cmd + " — /help"))
	}
	return true, nil
}

func todosText(todos []tool.Todo) string {
	if len(todos) == 0 {
		return StyleDim.Render("(no todos)")
	}
	sym := map[string]string{"pending": "[ ]", "in_progress": "[>]", "complete": "[x]", "cancelled": "[-]"}
	var sb strings.Builder
	for i, it := range todos {
		sb.WriteString(fmt.Sprintf("%2d. %s %s\n", i+1, sym[it.Status], it.Content))
	}
	return sb.String()
}

const helpText = `Commands
  /model [ref]        list or set model (provider/model-id from config.yaml)
  /mode [name]        manual · accept_edits · plan · yolo
  /skill:<name> [txt] load a skill; optional extra instruction text
  /skills             list discovered skills
  /resume             pick a previous session to continue
  /compact [focus]    summarize older context now (keep what matters)
  /context            where the context window is spent
  /mcp                MCP server status
  /todos              current todo list
  /clear              fresh transcript (same session)
  /new                brand-new session (keeps the old one for /resume)
  /exit               quit (or ctrl+c)

Keys
  enter send · tab complete commands and @paths · ↑↓ pick candidate · esc interrupt/clear
  @path attach a file/folder to your message (model gets a bounded excerpt)
  paste links or bulk text turn into [link]/[pasted] chips — expanded on send
  ctrl+v grabs the system clipboard; screenshots land as [image #N] attachments
  pasting a file path or file:// URI becomes an @mention; mentions show as ⛁ chips in history
  ctrl+p cycle model · shift+tab cycle permission mode
  ctrl+t toggle thinking blocks · ctrl+o toggle tool output
  ↑↓ recall your sent prompts (↑ from an empty input, ↓ back to a fresh one)
  ctrl+←→ jump words · shift+←→ / ctrl+shift+←→ mark chars or words (drag in the prompt too)
  marked text: release copies it, typing replaces it, esc clears the mark
  ctrl+c quit · mouse wheel / pgup / f scroll history
  y/n/a on permission prompts (a = always-allow the suggested rule)`

func (a *App) cmdModel(rest string) {
	if rest == "" {
		refs := a.cfg.ModelRefs()
		var sb strings.Builder
		sb.WriteString(StyleInfo.Render("Models (config.yaml):\n"))
		for _, r := range refs {
			marker := "  "
			if r == a.sess.ModelRef() {
				marker = "❯ "
			}
			sb.WriteString(StylePrompt.Render(marker) + StyleUser.Render(r) + "\n")
		}
		sb.WriteString(StyleFaint.Render("switch with /model <provider/model-id>"))
		a.addSection(sb.String())
		return
	}
	if msg := a.applyModel(rest); msg != "" {
		a.addSection(msg)
	}
}

// applyModel switches the live session to ref; returns a rendered status line.
func (a *App) applyModel(ref string) string {
	p, spec, err := a.cfg.LookupModel(ref)
	if err != nil {
		return StyleErr.Render(err.Error())
	}
	a.sess.SetModel(agentcore.NewProvider(p), p.Name, spec.ID, spec)
	return StyleInfo.Render("model → " + a.sess.ModelRef())
}

// cycleModel switches to the next configured model (ctrl+p).
func (a *App) cycleModel() {
	if a.busy {
		a.setStatus("still working — esc first, then ctrl+p")
		return
	}
	refs := a.cfg.ModelRefs()
	if len(refs) < 2 {
		a.setStatus("only one model configured — add more in config.yaml")
		return
	}
	cur := a.sess.ModelRef()
	idx := 0
	for i, r := range refs {
		if r == cur {
			idx = i
			break
		}
	}
	next := refs[(idx+1)%len(refs)]
	a.applyModel(next)
	a.setStatus("model → " + a.sess.ModelRef() + " · ctrl+p cycles")
}

// cycleMode rotates permission modes (shift+tab).
func (a *App) cycleMode() {
	if a.busy {
		a.setStatus("still working — esc first, then shift+tab")
		return
	}
	order := modeOrder
	cur := a.sess.Mode()
	idx := 0
	for i, m := range order {
		if m == cur {
			idx = i
			break
		}
	}
	next := order[(idx+1)%len(order)]
	a.sess.SetMode(next)
	a.setStatus("mode → " + next + " · shift+tab cycles")
}

func (a *App) cmdMode(rest string) {
	modes := modeDesc
	if rest == "" {
		var names []string
		for m := range modes {
			names = append(names, m)
		}
		sort.Strings(names)
		var sb strings.Builder
		for _, m := range names {
			marker := "  "
			if m == a.sess.Mode() {
				marker = "❯ "
			}
			sb.WriteString(StylePrompt.Render(marker+strings.ToUpper(m)) + "  " + StyleDim.Render(modes[m]) + "\n")
		}
		a.addSection(strings.TrimRight(sb.String(), "\n"))
		return
	}
	if _, ok := modes[rest]; !ok {
		a.addSection(StyleErr.Render("unknown mode — manual | accept_edits | plan | yolo"))
		return
	}
	a.sess.SetMode(rest)
	a.addSection(StyleInfo.Render("mode → " + rest))
}

// cmdNew swaps in a brand-new session on the same backend; the previous
// transcript stays on disk and is reachable via /resume.
func (a *App) cmdNew() {
	if a.busy {
		a.setStatus("still working — esc first, then /new")
		return
	}
	old := a.sess
	ns, err := NewSessionOn(a.cfg, old.Be)
	if err != nil {
		a.setStatus("new session: " + err.Error())
		return
	}
	old.Finish()
	a.sess = ns
	a.attachMCP(ns)
	a.bind(ns)
	a.sections, a.stream, a.streamThink = nil, "", ""
	a.status, a.usageLine = "", ""
	a.pinned = true
	a.addSection(Splash(a.cfg, a.w))
	if ns.Be.Remote() {
		a.addSection(StyleInfo.Render("remote session · " + ns.Be.Host()))
	}
	a.addSection(StyleInfo.Render("⑂ new session " + ns.ID + " — the old transcript stays available via /resume"))
	if len(ns.MCPServers) > 0 {
		a.addSection(StyleFaint.Render("mcp on demand: " + strings.Join(ns.MCPServers, ", ") + " — the agent connects what a task needs"))
	}
	a.refresh()
}

func (a *App) cmdContext() {
	used, window, perTool, sys := a.sess.ContextReport()
	var sb strings.Builder
	fmt.Fprintf(&sb, StyleInfo.Render("Context window: %s / %s (%.0f%%)\n"), fmtK(used), fmtK(window), 100*float64(used)/float64(window))
	fmt.Fprintf(&sb, "  %-16s %s\n", "system prompt", fmtK(sys))
	total := sys
	for _, n := range sortedKeys(perTool) {
		fmt.Fprintf(&sb, "  %-16s %s\n", n, fmtK(perTool[n]))
		total += perTool[n]
	}
	msgTok := used - total
	if msgTok < 0 {
		msgTok = 0
	}
	fmt.Fprintf(&sb, "  %-16s %s\n", "conversation", fmtK(msgTok))
	sb.WriteString(StyleFaint.Render("provider-reported totals where available; compact runs automatically at " +
		fmt.Sprintf("%d%%", a.cfg.Agent.CompactAtPercent)))
	a.addSection(sb.String())
}

func sortedKeys(m map[string]int) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (a *App) cmdCompact(focus string) {
	if a.busy {
		a.setStatus("wait for the turn to finish (esc to interrupt)")
		return
	}
	a.startAgent(func(ctx context.Context, onEvent func(agentcore.Event)) error {
		return a.sess.Compact(ctx, focus, onEvent)
	}, false)
}

func (a *App) cmdMCP() {
	if a.mcpMgr == nil || len(a.mcpMgr.Configured()) == 0 {
		a.addSection(StyleDim.Render("no MCP servers configured (mcp.servers in config.yaml)"))
		return
	}
	var sb strings.Builder
	connected := map[string]bool{}
	for _, n := range a.mcpMgr.Names() {
		connected[strings.SplitN(n, " ", 2)[0]] = true
		sb.WriteString(StyleToolOK.Render("✓ "+n) + "\n")
	}
	for _, n := range a.mcpMgr.Configured() {
		if connected[n] {
			continue
		}
		if e, bad := a.mcpMgr.Errors[n]; bad {
			sb.WriteString(StyleErr.Render("✗ "+n+": "+e) + "\n")
			continue
		}
		sb.WriteString(StyleDim.Render("○ " + n + " (not connected)" + "\n"))
	}
	if a.cfg.MCP.LazyLoad {
		sb.WriteString("\n" + StyleDim.Render("lazy: the agent runs mcp_connect <server> when a task needs it"))
	}
	out := strings.TrimRight(sb.String(), "\n")
	if out == "" {
		out = "(none configured)"
	}
	a.addSection(out)
}

func (a *App) cmdSkills() {
	skills := skill.Discovered(a.sess.ProjectDir(), a.cfg.Skills.Paths)
	if len(skills) == 0 {
		a.addSection(StyleDim.Render("no skills found in: " + strings.Join(a.cfg.Skills.Paths, ", ")))
		return
	}
	var sb strings.Builder
	for _, s := range skills {
		sb.WriteString(StylePrompt.Render("/skill:"+s.Name) + "  " + StyleDim.Render(s.Description) + "\n")
	}
	a.addSection(strings.TrimRight(sb.String(), "\n"))
}

// cmdSkill loads a skill bundle, injects it, and starts the model on it.
func (a *App) cmdSkill(name, extra string) tea.Cmd {
	if a.busy {
		a.setStatus("still working — esc first")
		return nil
	}
	body, err := skill.Load(a.sess.ProjectDir(), a.cfg.Skills.Paths, name)
	if err != nil {
		a.addSection(StyleErr.Render(err.Error()))
		return nil
	}
	if extra != "" {
		body += "\n\nUser's additional instruction: " + extra
	}
	a.sess.InjectSkill(name, body)
	a.addSection(StylePrompt.Render("❯ ") + StyleUser.Render("/skill:"+name))
	a.startAgent(func(ctx context.Context, onEvent func(agentcore.Event)) error {
		return a.sess.Continue(ctx, onEvent)
	}, true)
	return nil
}
