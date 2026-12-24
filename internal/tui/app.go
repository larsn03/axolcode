// Package tui implements the AxolCode terminal interface (Bubble Tea).
package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/reflow/wordwrap"

	"github.com/larsn03/axolcode/internal/agentcore"
	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/mcp"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool/builtin"
)

// Version is set via ldflags at build time.
var Version = "0.17.1-dev"

// Messages exchanged with the agent goroutine.
type (
	evtMsg  struct{ ev agentcore.Event }
	doneMsg struct{ err error }
	permMsg struct {
		req   agentcore.PermissionRequest
		reply chan agentcore.PermissionReply
	}
	questionMsg struct {
		q     agentcore.Question
		reply chan string
	}
	tickMsg    time.Time
	escHoldMsg struct{} // timer: decide whether held esc/[ was mouse residue
)

type permState struct {
	req   agentcore.PermissionRequest
	reply chan agentcore.PermissionReply
}

type questionState struct {
	q     agentcore.Question
	reply chan string
}

// App is the Bubble Tea root model.
type App struct {
	cfg    *config.Config
	sess   *agentcore.Session
	mcpMgr *mcp.Manager
	prog   *tea.Program

	viewport viewport.Model
	input    textarea.Model
	spin     spinner.Model

	w, h  int
	ready bool

	sections    []section
	stream      string
	streamThink string
	pinned      bool
	busy        bool
	busyStart   time.Time
	toolsRun    int
	curTool     string
	usageLine   string

	perm     *permState
	question *questionState
	picker   *pickerState
	cmp      cmpState

	held      []string               // esc/[ suspects from possible split mouse reports
	lastWheel time.Time              // recent wheel means held suspects are residue
	pastes    map[int]string         // [pasted #N] / [link #N] chip payloads
	pasteImgs map[int]provider.Image // [image #N] chip payload, sent as real parts

	// mouse selection over the transcript (see select.go)
	vlines   []string // wrapped transcript lines, kept for hit-testing/copy
	selFrom  vpPos    // anchor corner
	selTo    vpPos    // moving corner
	selLive  bool     // drag in progress
	selShown bool     // finished selection still highlighted

	hist []string // sent prompts, oldest first (prompt history)
	hIdx int      // history cursor while browsing (-1 = off)

	iAnchor int  // input mark: anchor rune offset in the value (-1 = none)
	iLive   bool // mouse drag inside the prompt

	status   string
	quitting bool

	showThinking bool // ctrl+t: render/hide reasoning traces
	showTools    bool // ctrl+o: render/hide tool output bodies
}

// section is one transcript block. kind "md" renders raw markdown plus an
// optional thinking trace; "tool" keeps its head (⚡/✓ lines) always visible
// and its body behind the ctrl+o toggle.
type section struct {
	kind  string
	head  string
	body  string
	raw   string
	think string
	open  bool // tool section still running
}

// New builds the application.
func New(cfg *config.Config, sess *agentcore.Session, mcpMgr *mcp.Manager) *App {
	vp := viewport.New(80, 24)

	ta := textarea.New()
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.SetHeight(1)
	ta.CharLimit = 32000
	ta.SetWidth(76)

	sp := spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(lipgloss.NewStyle().Foreground(amber)))

	a := &App{cfg: cfg, sess: sess, mcpMgr: mcpMgr, viewport: vp, input: ta, spin: sp, pinned: true,
		showThinking: !cfg.UI.CollapseThinking, showTools: !cfg.UI.CollapseTools,
		iAnchor: -1, hIdx: -1, hist: loadHistory()}
	a.attachMCP(sess)
	a.input.Blur()
	ta.KeyMap.Paste.SetEnabled(false)

	a.bind(sess)
	return a
}

// attachMCP wires the MCP manager into a session's tool registry. With
// lazy_load (default) no server is connected yet: the model gets the
// mcp_connect helper and an advert in the system prompt. In auto-connect
// mode the live servers' tools are registered directly.
func (a *App) attachMCP(sess *agentcore.Session) {
	if a.mcpMgr == nil {
		return
	}
	builtin.RegisterMCP(sess.Reg, a.mcpMgr)
	if a.cfg.MCP.LazyLoad {
		sess.MCPServers = a.mcpMgr.Configured()
	} else {
		sess.MCPServers = nil
	}
}

// bind wires the UI callbacks onto a session (rebinds after /resume).
func (a *App) bind(sess *agentcore.Session) {
	sess.Ask = func(req agentcore.PermissionRequest) agentcore.PermissionReply {
		ch := make(chan agentcore.PermissionReply, 1)
		if a.prog != nil {
			a.prog.Send(permMsg{req: req, reply: ch})
		}
		return <-ch
	}
	sess.AskQ = func(q agentcore.Question) string {
		ch := make(chan string, 1)
		if a.prog != nil {
			a.prog.Send(questionMsg{q: q, reply: ch})
		}
		return <-ch
	}
}

// Run starts the program (called from cmd).
func (a *App) Run() error {
	ta := a.input
	_ = ta
	opts := []tea.ProgramOption{tea.WithAltScreen()}
	if a.cfg.UI.Mouse {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	p := tea.NewProgram(a, opts...)
	a.prog = p
	_, err := p.Run()
	if a.mcpMgr != nil {
		a.mcpMgr.Close()
	}
	a.sess.Finish()
	return err
}

// ---- tea.Model ----

func (a *App) Init() tea.Cmd {
	a.addSection(Splash(a.cfg, 80))
	if a.sess.Be.Remote() {
		a.addSection(StyleInfo.Render("remote session · " + a.sess.Be.Host()))
	}
	for name, errMsg := range a.mcpErrs() {
		a.addSection(StyleWarn.Render("mcp " + name + ": " + errMsg))
	}
	if a.mcpMgr != nil {
		if conns := a.mcpMgr.Names(); len(conns) > 0 {
			for _, name := range conns {
				a.addSection(StyleFaint.Render("mcp " + name + " connected"))
			}
		} else if len(a.sess.MCPServers) > 0 {
			a.addSection(StyleFaint.Render("mcp on demand: " + strings.Join(a.sess.MCPServers, ", ") + " — the agent connects what a task needs"))
		}
	}
	a.refresh()
	return tea.Batch(a.spin.Tick, a.focusInput())
}

func (a *App) focusInput() tea.Cmd { return a.input.Focus() }

// reMouseLeak matches SGR/X10 mouse reports that some terminals deliver
// split across reads: the ESC lands elsewhere and the remainder arrives as
// plain key runes — with or without the "[" — so match every fragment
// shape that can reach the input.
var reMouseLeak = regexp.MustCompile(`^(?:\x1b|\x1b\[|\[)?<\d{1,4}(;\d{1,4})*[Mm~]|^(?:\x1b|\[)?\d{1,4}(;\d{1,4}){2,}[Mm~]|^(?:\x1b)?\[M.{6}|^(?:;\d{1,4})+[Mm~]`)

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if km, ok := msg.(tea.KeyMsg); ok && reMouseLeak.MatchString(km.String()) {
		// a fragment of a split mouse report — any held esc/[ suspect was
		// the head of this very burst; swallow both and note mouse activity.
		a.held = nil
		a.lastWheel = time.Now()
		return a, nil
	}

	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
		for i := range a.sections { // re-render markdown at the new width
			if a.sections[i].kind == "md" {
				a.sections[i].head = ""
			}
		}
		a.ready = true
		a.resize()
		a.refresh()
		return a, nil

	case tickMsg:
		if a.busy {
			cmds = append(cmds, a.spin.Tick)
		}
		return a, tea.Batch(cmds...)

	case evtMsg:
		a.handleEvent(msg.ev)
		return a, nil

	case doneMsg:
		a.finishTurn(msg.err)
		return a, nil

	case permMsg:
		a.perm = &permState{req: msg.req, reply: msg.reply}
		a.refresh()
		return a, nil

	case questionMsg:
		a.question = &questionState{q: msg.q, reply: msg.reply}
		a.refresh()
		return a, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		a.spin, cmd = a.spin.Update(msg)
		return a, cmd

	case escHoldMsg:
		a.releaseHeld()
		return a, nil

	case copiedMsg:
		switch msg.n {
		case -1:
			a.setStatus("copy needs wl-copy, xclip or xsel")
		default:
			a.setStatus(fmt.Sprintf("copied %d characters to the clipboard", msg.n))
		}
		return a, nil

	case clipMsg:
		switch {
		case msg.mime != "":
			if n, ok := a.addPastedImage(msg.mime, msg.data); ok {
				a.insertChip(fmt.Sprintf("[image #%d]", n))
			}
		case msg.text != "":
			a.insertPaste(msg.text)
		default:
			a.setStatus("clipboard is empty")
		}
		a.updateCmp()
		return a, nil

	case tea.MouseMsg:
		a.held = nil // any real mouse event means the leaked bytes were mouse
		a.lastWheel = time.Now()
		// wheel over the transcript: browse old messages, wheel back re-pins
		if msg.Action == tea.MouseActionPress {
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				a.pinned = false
				a.viewport.LineUp(3)
				a.refresh()
			case tea.MouseButtonWheelDown:
				a.viewport.LineDown(3)
				a.checkPin()
				a.refresh()
			case tea.MouseButtonLeft:
				// press inside the prompt marks input text
				if off, ok := a.inPosAt(msg.X, msg.Y); ok {
					a.iAnchor, a.iLive = off, true
					inputSetCaret(&a.input, off)
					a.selLive, a.selShown = false, false
					a.refresh()
					return a, nil
				}
				// press inside the transcript starts a text selection
				if p, ok := a.vpCell(msg.X, msg.Y, false); ok {
					a.selFrom, a.selTo, a.selLive, a.selShown = p, p, true, false
					a.refresh()
				}
			}
		}
		// drag inside the prompt extends its mark
		if msg.Action == tea.MouseActionMotion && a.iLive {
			if off, ok := a.inPosAt(msg.X, msg.Y); ok {
				inputSetCaret(&a.input, off)
				a.refresh()
			}
			return a, nil
		}
		if msg.Action == tea.MouseActionRelease && a.iLive {
			a.iLive = false
			if off, ok := a.inPosAt(msg.X, msg.Y); ok {
				inputSetCaret(&a.input, off)
			}
			txt := a.inSelText()
			a.refresh()
			if txt == "" {
				a.iAnchor = -1
				a.setStatus("input mark cleared")
				return a, nil
			}
			return a, copyClipCmd(txt)
		}
		// drag extends the selection; release copies it to the clipboard
		if msg.Action == tea.MouseActionMotion && a.selLive {
			if p, ok := a.vpCell(msg.X, msg.Y, true); ok {
				a.selTo = p
				a.refresh()
			}
			return a, nil
		}
		if msg.Action == tea.MouseActionRelease && a.selLive {
			a.selLive = false
			if p, ok := a.vpCell(msg.X, msg.Y, true); ok {
				a.selTo = p
			}
			text := a.selectionText()
			a.selShown = text != ""
			a.refresh()
			if text == "" {
				a.setStatus("selection cleared")
				return a, nil
			}
			return a, copyClipCmd(text)
		}
		return a, nil
	}

	// Modal states get first refusal on keys.
	if a.picker != nil {
		var done bool
		var cmd tea.Cmd
		a.picker, done, cmd = a.updatePicker(msg)
		if done {
			a.picker = nil
		}
		return a, cmd
	}
	if a.perm != nil {
		if km, ok := msg.(tea.KeyMsg); ok {
			p := a.perm
			switch km.String() {
			case "y", "enter":
				p.reply <- agentcore.PermissionReply{Allow: true}
			case "a":
				p.reply <- agentcore.PermissionReply{Allow: true, Rule: p.req.SuggestRule}
			default:
				p.reply <- agentcore.PermissionReply{Allow: false}
			}
			a.perm = nil
			a.refresh()
			return a, nil
		}
		return a, nil
	}
	if a.question != nil {
		if km, ok := msg.(tea.KeyMsg); ok {
			q := a.question
			s := km.String()
			if s == "esc" {
				q.reply <- ""
				a.question = nil
				a.refresh()
				return a, nil
			}
			if len(q.q.Options) > 0 && s >= "1" && s <= "9" {
				idx := int(s[0] - '1')
				if idx < len(q.q.Options) {
					q.reply <- q.q.Options[idx]
					a.question = nil
					a.refresh()
					return a, nil
				}
			}
		}
		// free-form answers use the regular input
	}

	// Bracketed paste arrives as one flagged KeyMsg (or, on terminals
	// without the markers, as one long rune burst): turn it into a chip
	// instead of flooding the input (pi-style).
	if km, ok := msg.(tea.KeyMsg); ok && (km.Paste || (km.Type == tea.KeyRunes && len(km.Runes) >= pasteChipRuneLen)) {
		a.insertPaste(string(km.Runes))
		a.updateCmp()
		return a, nil
	}

	// Some terminals slice SGR mouse reports into fragments: a lone "esc" or
	// "[" lands in the input and a full report follows milliseconds later.
	// Hold these suspects; if a mouse fragment or mouse event trails them,
	// swallow the whole burst, otherwise replay them as real keystrokes.
	if km, ok := msg.(tea.KeyMsg); ok {
		switch km.String() {
		case "esc", "[", "alt+[", "alt+<", "alt+;", "alt+M":
			// a split SGR report arrives as ESC-prefixed crumbs: terminals
			// that flush "\x1b[" early deliver it as alt+'[' or plain esc/[, and the numeric fragment trails milliseconds later.
			a.held = append(a.held, km.String())
			return a, tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return escHoldMsg{} })
		}
		if len(a.held) > 0 {
			a.releaseHeld()
		}
	}

	if km, ok := msg.(tea.KeyMsg); ok {
		switch km.String() {
		case "ctrl+c":
			if a.busy {
				a.sess.Cancel()
				a.setStatus("interrupting…")
			} else {
				a.quitting = true
				return a, tea.Quit
			}
			return a, nil
		case "esc":
			return a, a.doEsc()
		case "ctrl+v":
			// our own paste: prefers an image on the clipboard, else text.
			return a, a.clipboardCmd()
		case "enter":
			if a.cmp.on && !a.cmpSelectedExact() {
				a.cmpAccept()
				return a, nil
			}
			if a.busy && a.question == nil {
				a.setStatus("still working — ESC to interrupt")
				return a, nil
			}
			text := strings.TrimSpace(a.input.Value())
			if text == "" {
				return a, nil
			}
			if text == "exit" || text == "quit" {
				a.quitting = true
				return a, tea.Quit
			}
			if a.question != nil {
				q := a.question
				a.question = nil
				q.reply <- text
				a.input.Reset()
				a.iAnchor = -1
				a.hIdx = -1
				a.refresh()
				return a, nil
			}
			a.input.Reset()
			a.iAnchor = -1
			a.hIdx = -1
			handled, cmd := a.handleCommand(text)
			if handled {
				a.closeCmp()
				a.refresh()
				return a, cmd
			}
			a.startTurn(text)
			a.closeCmp()
			return a, nil
		case "shift+tab":
			a.cycleMode()
			return a, nil
		case "ctrl+p":
			a.cycleModel()
			return a, nil
		case "ctrl+t":
			a.showThinking = !a.showThinking
			a.setStatus("thinking blocks " + boolWord(a.showThinking))
			return a, nil
		case "ctrl+o":
			a.showTools = !a.showTools
			a.setStatus("tool output " + boolWord(a.showTools))
			return a, nil
		case "pgup":
			a.pinned = false
			a.viewport.LineUp(a.h / 3)
			return a, nil
		case "ctrl+u":
			if a.input.Value() == "" {
				a.pinned = false
				a.viewport.LineUp(a.h / 3)
				return a, nil
			}
		case "tab":
			if a.cmp.on {
				a.cmpAccept()
				return a, nil
			}
		case "up":
			if a.cmp.on {
				a.cmpMove(-1)
				return a, nil
			}
			if a.histStep(-1) {
				return a, nil
			}
		case "down":
			if a.cmp.on {
				a.cmpMove(1)
				return a, nil
			}
			if a.histStep(1) {
				return a, nil
			}
		case "pgdown", "f":
			a.viewport.LineDown(a.h / 3)
			a.checkPin()
			return a, nil
		case "ctrl+d":
			if a.input.Value() == "" {
				a.viewport.LineDown(a.h / 3)
				a.checkPin()
				return a, nil
			}
		case "ctrl+left":
			a.iAnchor = -1
			return a, a.inFeed(tea.KeyLeft, true)
		case "ctrl+right":
			a.iAnchor = -1
			return a, a.inFeed(tea.KeyRight, true)
		case "shift+left", "shift+right", "ctrl+shift+left", "ctrl+shift+right":
			// shift marks one character, ctrl+shift one word: the caret
			// rides the textarea's own (alt+)bindings, the anchor stays.
			if a.iAnchor < 0 {
				a.iAnchor = inputCaret(a.input)
			}
			s := km.String()
			dir := tea.KeyLeft
			if strings.HasSuffix(s, "right") {
				dir = tea.KeyRight
			}
			return a, a.inFeed(dir, strings.HasPrefix(s, "ctrl+"))
		}
	}

	// mark bookkeeping: a plain cursor move drops the mark; typing or
	// deleting replaces the marked range (the key then falls through and
	// lands at the seam).
	if a.iAnchor >= 0 {
		if km, ok := msg.(tea.KeyMsg); ok {
			switch km.String() {
			case "backspace", "delete", "alt+backspace", "ctrl+w", "alt+delete", "alt+d", "ctrl+u", "ctrl+k":
				if a.takeSel() {
					a.resizeInput()
					a.updateCmp()
					return a, nil
				}
				a.iAnchor = -1
			default:
				if (km.Type == tea.KeyRunes && !km.Paste) || km.Type == tea.KeySpace {
					a.takeSel()
				} else {
					a.iAnchor = -1
				}
			}
		}
	}

	// history bookkeeping: navigating keeps the browse, editing detaches
	// (the recalled text becomes yours; the next ↑ starts from newest).
	if a.hIdx >= 0 {
		if km, ok := msg.(tea.KeyMsg); ok {
			switch km.String() {
			case "up", "down", "left", "right", "home", "end", "ctrl+left", "ctrl+right":
				// caret stays inside the recalled prompt
			default:
				a.hIdx = -1
			}
		}
	}

	// bracketed paste chip safety net: any paste that reaches this far
	// still lands in the input as-is.
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	a.resizeInput()
	a.updateCmp()
	return a, cmd
}

// doEsc is the ESC action, shared by the key handler and the mouse-fragment
// replay above.
func (a *App) doEsc() tea.Cmd {
	if a.clearSel() {
		a.refresh()
		a.setStatus("selection cleared")
		return nil
	}
	if a.iAnchor >= 0 {
		a.iAnchor = -1
		a.refresh()
		a.setStatus("input mark cleared")
		return nil
	}
	if a.cmp.on {
		a.closeCmp()
		return nil
	}
	if a.busy {
		a.sess.Cancel()
		a.setStatus("interrupting…")
	} else {
		a.input.Reset()
		a.iAnchor = -1
		a.hIdx = -1
		a.setStatus("")
	}
	return nil
}

// releaseHeld replays held esc/[/alt+ suspects as the genuine keystrokes
// they were. Mouse residue never gets here as a timeout: the trailing
// fragment of a split SGR report trips the leak filter (or a real
// MouseMsg lands), and both drop the held chain outright. Swallowing on
// timeout instead would eat a real ESC typed right after scrolling.
func (a *App) releaseHeld() {
	if len(a.held) == 0 {
		return
	}
	chain := a.held
	a.held = nil
	for _, h := range chain {
		if h == "esc" {
			a.doEsc()
		} else {
			a.takeSel()
			a.hIdx = -1
			a.input.InsertString(strings.TrimPrefix(h, "alt+"))
		}
	}
	a.resizeInput()
	a.updateCmp()
}

// resizeInput grows the textarea with its content (1..6 display rows).
// Wrapped rows count, so a long single-line prompt stays fully visible.
func (a *App) resizeInput() {
	n := len(inputRows(a.input))
	if n < 1 {
		n = 1
	}
	if n > 6 {
		n = 6
	}
	if n != a.input.Height() && a.w > 0 {
		a.input.SetHeight(n)
		a.resize()
		a.refresh()
	}
}

func (a *App) View() string {
	if !a.ready {
		return "warming up the axolotl…"
	}
	var sb strings.Builder
	sb.WriteString(a.header())
	sb.WriteString("\n")
	if a.picker != nil {
		block := strings.TrimRight(a.pickerView(), "\n")
		n := strings.Count(block, "\n") + 1
		sb.WriteString(block)
		sb.WriteString("\n")
		if pad := a.h - lipgloss.Height(a.header()) - n - 1 /* hint */ - 2; /* footer */ pad > 0 {
			sb.WriteString(strings.Repeat("\n", pad))
		}
		sb.WriteString(StyleFaint.Render("type to filter · ↑↓ move · enter resume · d delete · esc back"))
		sb.WriteString("\n" + a.footer())
		return sb.String()
	}
	sb.WriteString(a.viewport.View())
	sb.WriteString("\n")

	switch {
	case a.perm != nil:
		sb.WriteString(a.permView())
	case a.question != nil:
		sb.WriteString(a.questionView())
	default:
		if a.cmp.on {
			sb.WriteString(a.cmpView())
			sb.WriteString("\n")
		}
		sb.WriteString(a.statusLine())
		sb.WriteString("\n")
		sb.WriteString(a.inputView())
	}
	sb.WriteString("\n" + a.footer())
	return sb.String()
}

// ---- layout helpers ----

func (a *App) resize() {
	if a.w < 40 {
		a.w = 40
	}
	inputH := a.input.Height()
	// view rows: header + viewport + cmp + status + input + 2-row footer
	used := lipgloss.Height(a.header()) + 1 /* status */ + inputH + a.cmpHeight() + 2 /* footer */
	vpH := a.h - used
	if vpH < 3 {
		vpH = 3
	}
	a.viewport.Width = a.w
	a.viewport.Height = vpH
	a.input.SetWidth(a.w - 3)
	a.resizeInput()
}

func (a *App) header() string {
	if a.sess == nil { // headless tests drive the input directly
		return ""
	}
	used, window := a.sess.CtxUsed(), a.sess.ContextWindow()
	mode := a.sess.Mode()
	bar := ctxBar(used, window)
	host := "local"
	if a.sess.Be.Remote() {
		host = a.sess.Be.Host()
	}
	left := fmt.Sprintf(" %s ", a.sess.ModelRef())
	mid := " " + strings.ToUpper(mode) + " "
	style, ok := StyleMode[mode]
	if !ok {
		style = StyleInfo
	}
	right := fmt.Sprintf("%s %s %s ", StyleFaint.Render(usageBar(used, window)), bar, StyleFaint.Render("· "+host))
	gap := a.w - lipgloss.Width(left) - lipgloss.Width(mid) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	head := lipgloss.JoinHorizontal(lipgloss.Left,
		StylePrompt.Render(strings.Repeat("━", min(12, a.w))),
		StylePrompt.Render(left),
		style.Render(mid),
		StyleFaint.Render(strings.Repeat(" ", gap)),
		right,
	)
	// the selection hit-test assumes the header is exactly one line
	if a.w > 0 && lipgloss.Width(head) > a.w {
		return ansi.Truncate(head, a.w, "")
	}
	return head
}

func (a *App) statusLine() string {
	if a.status != "" {
		return StyleWarn.Render(a.status)
	}
	if !a.pinned {
		return StyleFaint.Render("[f] back to live · history above")
	}
	return ""
}

// footer is the permanent status bar at the very bottom: mode, model, host,
// context fill, todos and live turn state.
func (a *App) footer() string {
	mode := a.sess.Mode()
	st, ok := StyleMode[mode]
	if !ok {
		st = StyleInfo
	}
	var parts []string
	parts = append(parts, st.Render(" "+strings.ToUpper(mode)+" "))
	parts = append(parts, StyleUser.Render(a.sess.ModelRef()))
	host := "local"
	if a.sess.Be.Remote() {
		host = a.sess.Be.Host()
	}
	parts = append(parts, lipgloss.NewStyle().Foreground(teal).Bold(true).Render(host))
	if d := shortPath(a.sess.ProjectDir()); d != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(teal).Render("⌂ "+d))
	}

	used, window := a.sess.CtxUsed(), a.sess.ContextWindow()
	if window > 0 {
		frac := float64(used) / float64(window)
		ctxCol := lipgloss.NewStyle().Foreground(green).Bold(true)
		switch {
		case frac > 0.9:
			ctxCol = StyleErr
		case frac > 0.7:
			ctxCol = StyleWarn
		}
		parts = append(parts, ctxCol.Render(fmt.Sprintf("ctx %.0f%% %s/%s", 100*frac, fmtK(used), fmtK(window))))
	}
	if todos := a.sess.Todos(); len(todos) > 0 {
		done := 0
		for _, t := range todos {
			if t.Status == "complete" || t.Status == "cancelled" {
				done++
			}
		}
		parts = append(parts, StyleWarn.Render(fmt.Sprintf("todos %d/%d", done, len(todos))))
	}

	var right string
	switch {
	case a.perm != nil:
		parts = append(parts, StyleWarn.Render("permission prompt · y / n / a"))
	case a.question != nil:
		parts = append(parts, StyleWarn.Render("axol asks you something"))
	case a.busy:
		parts = append(parts, StyleWarn.Render(fmt.Sprintf("working %s · %d tool call(s)",
			time.Since(a.busyStart).Truncate(time.Second), a.toolsRun)))
	default:
		right = StylePrompt.Render("AxolCode v") + StyleUser.Render(strings.TrimPrefix(Version, "v"))
	}

	sep := StyleFaint.Render(" · ")
	left := strings.Join(parts, sep)
	line := left
	if right != "" {
		gap := a.w - 2 /* bar padding */ - lipgloss.Width(left) - lipgloss.Width(right)
		if gap < 2 {
			gap = 2
			line = left + " " + right
		} else {
			line = left + strings.Repeat(" ", gap) + right
		}
	}
	bar := lipgloss.NewStyle().Background(bgPrompt).Foreground(fgDim).Padding(0, 1).Width(a.w)
	return bar.Render(line) + "\n" + bar.Render(a.shortcutsLine())
}

// kcol paints a key name in the shortcut row.
func kcol(s string) string  { return StyleInfo.Render(s) }
func kpink(s string) string { return StylePrompt.Render(s) }

// shortcutsLine is the second footer row: keys that apply to the current state.
func (a *App) shortcutsLine() string {
	sep := StyleFaint.Render(" · ")
	var toks []string
	switch {
	case a.perm != nil:
		toks = []string{StyleToolOK.Render("y") + StyleFaint.Render(" allow"),
			kcol("a") + StyleFaint.Render(" allow + remember rule"),
			StyleErr.Render("n") + StyleFaint.Render(" deny")}
	case a.question != nil:
		toks = []string{kcol("1-9") + StyleFaint.Render(" choose an option"),
			kcol("enter") + StyleFaint.Render(" send typed answer"),
			kcol("esc") + StyleFaint.Render(" cancel")}
	case a.busy:
		toks = []string{StyleWarn.Render("esc") + StyleFaint.Render(" interrupt the turn"),
			StyleWarn.Render("ctrl+c") + StyleFaint.Render(" interrupts too")}
	case a.picker != nil:
		toks = []string{kcol("type") + StyleFaint.Render(" filter"),
			kcol("↑↓") + StyleFaint.Render(" move"),
			kcol("enter") + StyleFaint.Render(" resume"),
			kcol("d") + StyleFaint.Render(" delete"),
			kcol("esc") + StyleFaint.Render(" back")}
	default:
		toks = []string{kpink("tab") + StyleFaint.Render(" complete"),
			kcol("enter") + StyleFaint.Render(" send"),
			kpink("ctrl+p") + StyleFaint.Render(" model"),
			kpink("⇧tab") + StyleFaint.Render(" mode"),
			kcol("ctrl+←→") + StyleFaint.Render(" word"),
			kcol("shift+←→") + StyleFaint.Render(" mark"),
			kcol("ctrl+t") + StyleFaint.Render(" think"),
			kcol("↑↓") + StyleFaint.Render(" history"),
			kcol("esc") + StyleFaint.Render(" clear"),
			kcol("ctrl+c") + StyleFaint.Render(" quit")}
	}
	line := strings.Join(toks, sep)
	if a.w > 0 && lipgloss.Width(line) > a.w-2 {
		// narrow terminal: shed the least essential hints, then hard-truncate
		for _, drop := range []string{"history", "complete", "remember rule", "rule", "model", "mode", "word", "mark", "think", "interrupts too", "clear"} {
			if lipgloss.Width(strings.Join(toks, sep)) <= a.w-2 {
				break
			}
			var kept []string
			for _, t := range toks {
				if !strings.Contains(t, drop) {
					kept = append(kept, t)
				}
			}
			toks = kept
		}
		line = strings.Join(toks, sep)
		if lipgloss.Width(line) > a.w-2 {
			line = ansi.Truncate(line, a.w-2, "")
			if line == "" {
				line = " "
			}
		}
	}
	return line
}

func (a *App) inputView() string {
	prompt := StylePrompt.Render("❯ ")
	view := a.input.View()
	if a.iAnchor >= 0 {
		view = a.paintInputSel(view)
	}
	return prompt + view
}

func (a *App) permView() string {
	p := a.perm.req
	var sb strings.Builder
	sb.WriteString(StyleWarn.Render("permission · " + p.Reason))
	sb.WriteString("  ")
	sb.WriteString(StyleFaint.Render("host: " + p.Host))
	sb.WriteString("\n")
	sb.WriteString(StyleToolName.Render("  " + p.Tool))
	sb.WriteString("  ")
	sb.WriteString(StyleUser.Render(truncate(p.Preview, a.w-12)))
	if p.Path != "" {
		sb.WriteString("\n")
		sb.WriteString(StyleFaint.Render("  path: " + p.Path))
	}
	sb.WriteString("\n")
	sb.WriteString(StylePrompt.Render("  [y] yes · [a] always: "))
	sb.WriteString(StyleDim.Render(truncate(p.SuggestRule, 40)))
	sb.WriteString(" · [n] no")
	return sb.String()
}

func (a *App) questionView() string {
	q := a.question.q
	var sb strings.Builder
	sb.WriteString(StyleInfo.Render("? " + q.Text))
	for i, o := range q.Options {
		if i < 9 {
			sb.WriteString(fmt.Sprintf("\n  %s %s", StylePrompt.Render(fmt.Sprintf("%d)", i+1)), StyleUser.Render(o)))
		}
	}
	if len(q.Options) > 0 {
		sb.WriteString("\n")
		sb.WriteString(StyleFaint.Render("  press 1-9 · or type an answer · esc to skip"))
	} else {
		sb.WriteString("\n" + StyleFaint.Render("  type an answer · esc to skip"))
	}
	return sb.String() + "\n" + a.inputView()
}

// ---- content management ----

func (a *App) addSection(s string) {
	a.addSec(section{head: s})
}

func (a *App) addSec(s section) {
	a.sections = append(a.sections, s)
	if len(a.sections) > 400 {
		a.sections = a.sections[len(a.sections)-300:]
	}
	a.refresh()
}

func (a *App) setStatus(s string) {
	a.status = s
	a.refresh()
}

// refresh rebuilds viewport content from sections plus the live stream.
// Thinking blocks obey ctrl+t, tool bodies obey ctrl+o; assistant text is
// rendered as markdown both live and after completion.
func (a *App) refresh() {
	var sb strings.Builder
	for i, s := range a.sections {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		switch s.kind {
		case "md":
			if s.think != "" && a.showThinking {
				sb.WriteString(styleThinkBlock(s.think, a.w) + "\n\n")
			}
			if s.head == "" { // render markdown once, cache in head
				a.sections[i].head = renderMarkdown(s.raw, a.w)
			}
			sb.WriteString(a.sections[i].head)
		case "tool":
			sb.WriteString(s.head)
			if s.body != "" && a.showTools {
				sb.WriteString("\n" + s.body)
			}
		case "think":
			if a.showThinking {
				sb.WriteString(s.head)
			}
		default:
			sb.WriteString(s.head)
		}
	}
	content := sb.String()
	var live string
	if a.streamThink != "" && a.showThinking {
		live += styleThinkBlock(a.streamThink, a.w) + "\n\n"
	}
	if a.stream != "" {
		live += StylePrompt.Render("… ") + styleStream(a.stream, a.w)
	}
	if live != "" {
		content += "\n\n" + live
	}
	wrapped := wrapToWidth(content, a.w)
	a.vlines = strings.Split(wrapped, "\n")
	if a.selLive || a.selShown {
		if from, to, ok := a.normalizedSel(); ok {
			wrapped = strings.Join(overlaySelect(a.vlines, from, to), "\n")
		}
	}
	a.viewport.SetContent(wrapped)
	if a.pinned {
		a.viewport.SetYOffset(1 << 30)
	}
}

func (a *App) checkPin() {
	if a.viewport.AtBottom() {
		a.pinned = true
	}
}

// wrapToWidth soft-wraps text to the terminal width so long tool output and
// error lines stay readable instead of being clipped at the right edge.
func wrapToWidth(s string, w int) string {
	if w < 24 {
		return s
	}
	return wordwrap.String(s, w)
}

func (a *App) commitStream() {
	a.stream = ""
	a.streamThink = ""
}

// ---- turn lifecycle ----

func (a *App) startTurn(text string) {
	base, _ := a.expandPastes(text)
	a.pushHistory(base) // ↑ recalls sent prompts later; chips already unfolded
	a.addSection(StylePrompt.Render("❯ ") + StyleUser.Render(chipMentions(truncateLines(text, 20))))
	a.startAgent(func(ctx context.Context, onEvent func(agentcore.Event)) error {
		// @-mentions expand into bounded file excerpts (or real image
		// attachments for vision models); the transcript above keeps the
		// raw text the user typed.
		base, imgs := a.expandPastes(text)
		txt, more := a.expandAt(base)
		return a.sess.Run(ctx, txt, append(imgs, more...), onEvent)
	}, text != "")
}

func (a *App) startAgent(fn func(context.Context, func(agentcore.Event)) error, userShown bool) {
	a.busy = true
	a.busyStart = time.Now()
	a.toolsRun = 0
	a.status = ""
	go func() {
		err := fn(context.Background(), func(ev agentcore.Event) {
			if a.prog != nil {
				a.prog.Send(evtMsg{ev: ev})
			}
		})
		if a.prog != nil {
			a.prog.Send(doneMsg{err: err})
		}
	}()
}

func (a *App) handleEvent(ev agentcore.Event) {
	switch ev.Kind {
	case agentcore.EvDelta:
		a.stream += ev.Text
		a.refresh()
	case agentcore.EvThinking:
		a.streamThink += ev.Text
		a.refresh()
	case agentcore.EvAssistantEnd:
		a.commitStream()
		a.addSec(section{kind: "md", raw: ev.Text, think: ev.Thinking})
	case agentcore.EvToolStart:
		a.toolsRun++
		a.curTool = ev.Name
		a.addSec(section{kind: "tool", open: true, head: fmt.Sprintf("%s %s %s",
			StylePrompt.Render("⚡"), StyleToolName.Render(ev.Name), StyleDim.Render(truncate(ev.Preview, a.w-lipgloss.Width(ev.Name)-8)))})
		a.refresh()
	case agentcore.EvToolEnd:
		head, body := renderToolOutcome(ev.Name, ev.Result)
		if i := lastOpenTool(a.sections); i >= 0 {
			a.sections[i].head += "\n" + head
			a.sections[i].body = body
			a.sections[i].open = false
			a.refresh()
		} else {
			a.addSec(section{kind: "tool", head: head, body: body})
		}
	case agentcore.EvInfo:
		a.addSection(StyleInfo.Render("ℹ " + ev.Text))
	case agentcore.EvError:
		a.addSection(StyleErr.Render("✗ " + ev.Text))
	case agentcore.EvUsage:
		a.usageLine = ev.Text
	case agentcore.EvCompact:
		a.addSection(StyleSubtleBox.Render("⑂ context compacted") + "\n" +
			StyleFaint.Render(truncateLines(ev.Text, 10)))
	}
}

func (a *App) finishTurn(err error) {
	a.busy = false
	a.commitStream()
	switch {
	case err == nil:
	case err == agentcore.ErrInterrupted:
		a.addSection(StyleWarn.Render("⚠ interrupted by user"))
	default:
		a.addSection(StyleErr.Render("✗ " + err.Error()))
	}
	a.status = ""
	a.refresh()
}

// ---- small helpers ----

func (a *App) mcpErrs() map[string]string {
	if a.mcpMgr == nil {
		return nil
	}
	return a.mcpMgr.Errors
}

func styleStream(s string, w int) string {
	if out := renderMarkdown(s, w); out != "" {
		return out
	}
	return s
}

// lastOpenTool returns the index of the newest still-running tool section.
func lastOpenTool(secs []section) int {
	for i := len(secs) - 1; i >= 0; i-- {
		if secs[i].kind == "tool" && secs[i].open {
			return i
		}
	}
	return -1
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func truncateLines(s string, maxLines int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[:maxLines], "\n") + fmt.Sprintf("\n… (%d more lines)", len(lines)-maxLines)
}

func ctxBar(used, window int) string {
	if window <= 0 {
		return ""
	}
	const width = 14
	frac := float64(used) / float64(window)
	filled := int(frac * width)
	if filled > width {
		filled = width
	}
	col := green
	switch {
	case frac > 0.9:
		col = red
	case frac > 0.7:
		col = amber
	}
	st := lipgloss.NewStyle().Foreground(col)
	return st.Render(strings.Repeat("#", filled)) + StyleFaint.Render(strings.Repeat("·", width-filled))
}

func usageBar(used, window int) string {
	return fmt.Sprintf("%s/%s", fmtK(used), fmtK(window))
}

func fmtK(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

var _ = utf8.RuneLen
