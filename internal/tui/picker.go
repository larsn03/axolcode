package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/larsn03/axolcode/internal/agentcore"
	"github.com/larsn03/axolcode/internal/session"
)

type pickerState struct {
	items   []session.Summary
	filter  string
	sel     int
	loading bool
	err     string
}

type resumeDoneMsg struct {
	sess *agentcore.Session
	sum  session.Summary
	err  string
}

func (a *App) openPicker() {
	if a.busy {
		a.setStatus("finish the current turn first")
		return
	}
	a.picker = &pickerState{loading: true}
	a.refresh()
	go func() {
		items, err := session.List(SessionsDir())
		var filtered []session.Summary
		_ = filtered
		p := &pickerState{items: items}
		if err != nil {
			p.err = err.Error()
		}
		if a.prog != nil {
			a.prog.Send(pickerReadyMsg{p})
		}
	}()
}

type pickerReadyMsg struct{ p *pickerState }

func (a *App) updatePicker(msg tea.Msg) (*pickerState, bool, tea.Cmd) {
	p := a.picker

	if rm, ok := msg.(pickerReadyMsg); ok {
		p = rm.p
		if len(p.items) == 0 {
			p.err = "no sessions yet"
		}
		return p, false, nil
	}
	if rm, ok := msg.(resumeDoneMsg); ok {
		if rm.err != "" {
			p.err = rm.err
			return p, false, nil
		}
		// swap sessions
		a.sess.Finish()
		a.sess = rm.sess
		a.attachMCP(a.sess)
		a.bind(a.sess)
		a.sections = nil
		a.addSection(Splash(a.cfg, a.w))
		a.replayTranscript()
		a.addSection(StyleInfo.Render(fmt.Sprintf("⟳ resumed session %s — %q (%d messages restored, continue below)",
			rm.sum.ID, rm.sum.Title, len(rm.sess.Msgs()))))
		a.refresh()
		return p, true, nil
	}

	km, ok := msg.(tea.KeyMsg)
	if !ok {
		return p, false, nil
	}
	switch km.String() {
	case "esc", "q":
		return p, true, nil
	case "up", "k":
		if p.sel > 0 {
			p.sel--
		}
	case "down", "j":
		if p.sel < len(p.visible())-1 {
			p.sel++
		}
	case "enter":
		vis := p.visible()
		if p.sel < len(vis) {
			p.loading = true
			sel := vis[p.sel]
			go a.doResume(sel)
		}
	case "backspace":
		if len(p.filter) > 0 {
			p.filter = p.filter[:len(p.filter)-1]
			p.sel = 0
		}
	case "d":
		vis := p.visible()
		if p.sel < len(vis) {
			_ = session.Delete(SessionsDir(), vis[p.sel].ID)
			p.items = append(p.items[:p.sel], p.items[p.sel+1:]...)
			if p.sel >= len(p.visible()) && p.sel > 0 {
				p.sel--
			}
		}
	default:
		if len(km.String()) == 1 && km.String() != "space" {
			p.filter += km.String()
			p.sel = 0
		}
	}
	return p, false, nil
}

// pickerView renders the resume list inside the viewport area.
func (a *App) pickerView() string {
	p := a.picker
	if p.loading {
		return StyleInfo.Render("… loading sessions" + strings.Repeat(" ", 0))
	}
	vis := p.visible()
	var sb strings.Builder
	sb.WriteString(StylePrompt.Render("resume session"))
	sb.WriteString(StyleDim.Render("  (" + fmt.Sprint(len(vis)) + " of " + fmt.Sprint(len(p.items)) + ")"))
	if p.filter != "" {
		sb.WriteString(StyleFaint.Render("  filter: " + p.filter + "▏"))
	}
	if p.err != "" {
		sb.WriteString("\n" + StyleErr.Render(p.err))
	}
	sb.WriteString("\n")
	const rows = 12
	start := 0
	if p.sel >= rows {
		start = p.sel - rows + 1
	}
	for i, it := range vis[start:min(start+rows, len(vis))] {
		idx := start + i
		marker := "  "
		st := StyleUser
		if idx == p.sel {
			marker = "❯ "
			st = StylePrompt
		}
		when := time.Since(it.Updated).Truncate(time.Minute)
		line := fmt.Sprintf("%s%-42s %s", marker, truncate(it.Title, 42),
			StyleFaint.Render(fmt.Sprintf("%v ago · %d turns · %s%s", when, it.Turns, it.Model, remoteMark(it.Remote))))
		sb.WriteString(st.Render(truncate(line, a.w)) + "\n")
	}
	if len(vis) == 0 && p.err == "" {
		sb.WriteString(StyleDim.Render("no sessions match"))
	}
	return sb.String()
}

func remoteMark(r string) string {
	if r == "" {
		return ""
	}
	return " · " + r
}

// visible applies the substring filter.
func (p *pickerState) visible() []session.Summary {
	if p.filter == "" {
		return p.items
	}
	f := strings.ToLower(p.filter)
	var out []session.Summary
	for _, it := range p.items {
		if strings.Contains(strings.ToLower(it.Title+" "+it.Project+" "+it.ID+" "+it.Model), f) {
			out = append(out, it)
		}
	}
	return out
}

// doResume rebuilds a session for the chosen transcript (may dial SSH).
func (a *App) doResume(sum session.Summary) {
	sess, err := ResumeSession(a.cfg, SessionsDir(), sum)
	if a.prog != nil {
		a.prog.Send(resumeDoneMsg{sess: sess, sum: sum, err: err})
	}
}
