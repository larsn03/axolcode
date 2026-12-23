package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/larsn03/axolcode/internal/skill"
)

// Inline slash-command autocompletion: candidates render above the input,
// tab accepts, up/down move through the full list (window scrolls with it).

const maxCmpShown = 8

type cmpState struct {
	list []cmdEntry
	sel  int
	on   bool
}

// updateCmp recomputes candidates from the current input value.
func (a *App) updateCmp() {
	v := a.input.Value()
	if !strings.HasPrefix(v, "/") {
		a.closeCmp()
		return
	}
	lower := strings.ToLower(v)
	if rest, ok := strings.CutPrefix(lower, "/skill:"); ok {
		if !strings.ContainsAny(rest, " \t\n") {
			var out []cmdEntry
			for _, s := range skill.Discovered(a.sess.ProjectDir(), a.cfg.Skills.Paths) {
				name := "/skill:" + s.Name
				if strings.HasPrefix(strings.ToLower(name), lower) {
					out = append(out, cmdEntry{name, s.Description, ""})
				}
			}
			a.setCmp(out)
			return
		}
	}
	// /mode and /model offer their arguments like /skill: offers skills
	if lower == "/mode" || strings.HasPrefix(lower, "/mode ") {
		arg := strings.ToLower(strings.TrimSpace(v[len("/mode"):]))
		if !strings.ContainsAny(arg, " \t\n") {
			var out []cmdEntry
			for _, m := range modeOrder {
				if arg == "" || strings.HasPrefix(m, arg) {
					name := "/mode " + m
					d := modeDesc[m]
					if m == a.sess.Mode() {
						d = "current mode — " + d
					}
					out = append(out, cmdEntry{name, d, name + " "})
				}
			}
			a.setCmp(out)
			return
		}
	}
	if lower == "/model" || strings.HasPrefix(lower, "/model ") {
		arg := strings.ToLower(strings.TrimSpace(v[len("/model"):]))
		if !strings.ContainsAny(arg, " \t\n") {
			var out []cmdEntry
			for _, ref := range a.cfg.ModelRefs() {
				if arg == "" || strings.Contains(strings.ToLower(ref), arg) {
					name := "/model " + ref
					d := "switch to this model"
					if ref == a.sess.ModelRef() {
						d = "current model"
					}
					out = append(out, cmdEntry{name, d, name + " "})
				}
			}
			a.setCmp(out)
			return
		}
	}
	if strings.ContainsAny(v, " \t\n") {
		a.closeCmp() // typing arguments — no completion
		return
	}
	var out []cmdEntry
	for _, e := range slashCmds {
		if strings.HasPrefix(strings.ToLower(e.baseName()), lower) {
			out = append(out, e)
		}
	}
	a.setCmp(out)
}

func (a *App) setCmp(list []cmdEntry) {
	prev := a.cmpHeight()
	a.cmp.list = list
	a.cmp.on = len(list) > 0
	if !a.cmp.on {
		a.cmp.list = nil
	}
	a.cmp.sel = max(0, min(a.cmp.sel, len(a.cmp.list)-1))
	if a.cmpHeight() != prev {
		a.resize()
	} else {
		a.refresh()
	}
}

func (a *App) closeCmp() {
	prev := a.cmpHeight()
	if prev == 0 {
		return
	}
	a.cmp.list = nil
	a.cmp.on = false
	a.cmp.sel = 0
	a.resize()
}

func (a *App) cmpShown() int {
	return min(len(a.cmp.list), maxCmpShown)
}

func (a *App) cmpHeight() int {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return 0
	}
	return a.cmpShown() + 1 // candidates + counter line
}

// cmpMove cycles the selection across the full list (dir=+1 down, -1 up);
// the rendered window scrolls so the selection never leaves sight.
func (a *App) cmpMove(dir int) {
	n := len(a.cmp.list)
	if !a.cmp.on || n == 0 {
		return
	}
	a.cmp.sel = (a.cmp.sel + dir + n) % n
	a.refresh()
}

// cmpWindow picks which slice of candidates to render around the selection.
func (a *App) cmpWindow() (top, shown int) {
	n := len(a.cmp.list)
	shown = min(n, maxCmpShown)
	if shown == 0 {
		return 0, 0
	}
	top = 0
	if a.cmp.sel >= maxCmpShown {
		top = a.cmp.sel - maxCmpShown + 1
	}
	if top > n-shown {
		top = n - shown
	}
	return top, shown
}

// cmpAccept copies the selected candidate into the input.
func (a *App) cmpAccept() {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return
	}
	e := a.cmp.list[a.cmp.sel]
	if e.ins != "" {
		val := e.ins
		a.input.SetValue(val)
		a.input.SetCursor(utf8.RuneCountInString(val))
		a.resizeInput()
		a.updateCmp()
		return
	}
	name := e.name
	if i := strings.IndexByte(name, ' '); i > 0 {
		name = name[:i]
	}
	val := name + " "
	if strings.HasSuffix(name, ":") {
		val = name // /skill: takes its argument glued on — no trailing space
	}
	a.input.SetValue(val)
	a.input.SetCursor(utf8.RuneCountInString(val))
	a.resizeInput()
	a.updateCmp()
}

// cmpSelectedExact reports whether the input already equals the selected
// command (then enter should send instead of completing).
func (a *App) cmpSelectedExact() bool {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return true
	}
	name := a.cmp.list[a.cmp.sel].name
	in := strings.ToLower(strings.TrimSpace(a.input.Value()))
	if strings.EqualFold(in, name) {
		return true // argument already typed — enter sends
	}
	if i := strings.IndexByte(name, ' '); i > 0 {
		name = name[:i]
	}
	return strings.EqualFold(in, strings.ToLower(name))
}

func (a *App) cmpView() string {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return ""
	}
	var lines []string
	top, shown := a.cmpWindow()
	for i := top; i < top+shown; i++ {
		e := a.cmp.list[i]
		marker, nameSt := "  ", StyleDim
		if i == a.cmp.sel {
			marker, nameSt = "→ ", StyleUser
		}
		lines = append(lines, StylePrompt.Render(marker)+nameSt.Render(e.name)+
			"  "+StyleFaint.Render(e.desc))
	}
	lines = append(lines, StyleFaint.Render(fmt.Sprintf("(%d/%d · tab complete · ↑↓ move · enter accept)", a.cmp.sel+1, len(a.cmp.list))))
	return strings.Join(lines, "\n")
}
