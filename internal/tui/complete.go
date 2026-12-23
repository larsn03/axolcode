package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/larsn03/axolcode/internal/skill"
)

// Inline slash-command autocompletion, pi-style: candidates render under the
// input, tab accepts, up/down move through the list.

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
					out = append(out, cmdEntry{name, s.Description})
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
	a.cmp.sel = min(a.cmp.sel, max(a.cmpShown()-1, 0))
	a.cmp.sel = max(a.cmp.sel, 0)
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
	return a.cmpShown() + 1 // candidates + footer
}

// cmpMove cycles the selection (dir=+1 down, -1 up).
func (a *App) cmpMove(dir int) {
	n := a.cmpShown()
	if !a.cmp.on || n == 0 {
		return
	}
	a.cmp.sel = (a.cmp.sel + dir + n) % n
	a.refresh()
}

// cmpAccept copies the selected candidate into the input.
func (a *App) cmpAccept() {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return
	}
	name := a.cmp.list[min(a.cmp.sel, a.cmpShown()-1)].name
	if i := strings.IndexByte(name, ' '); i > 0 {
		name = name[:i]
	}
	val := name + " "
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
	name := a.cmp.list[min(a.cmp.sel, a.cmpShown()-1)].name
	if i := strings.IndexByte(name, ' '); i > 0 {
		name = name[:i]
	}
	return strings.EqualFold(strings.TrimSpace(a.input.Value()), name)
}

func (a *App) cmpView() string {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return ""
	}
	var lines []string
	for i := 0; i < a.cmpShown(); i++ {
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
