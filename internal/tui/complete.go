package tui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/larsn03/axolcode/internal/skill"
)

// Inline autocompletion: slash commands and @-file mentions. Candidates
// render above the input, tab accepts, up/down move through the full list
// (the window scrolls with the selection).

const maxCmpShown = 8

type cmpState struct {
	list  []cmdEntry
	sel   int
	on    bool
	at    bool // @-mention mode (completing a path at the end of the input)
	start int  // index of the '@' being completed
}

// updateCmp recomputes candidates from the current input value.
func (a *App) updateCmp() {
	v := a.input.Value()
	if !strings.HasPrefix(v, "/") {
		// @-mentions: complete file paths for a trailing "@token"
		if tok := lastToken(v); strings.HasPrefix(tok, "@") && utf8.RuneCountInString(tok) <= 256 {
			a.updateCmpAt(v, tok)
			return
		}
		a.closeCmp()
		return
	}
	a.cmp.at = false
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

// lastToken is the trailing whitespace-delimited word ("" when the input
// ends with whitespace).
func lastToken(v string) string {
	if v == "" || strings.ContainsAny(v[len(v)-1:], " \t\n") {
		return ""
	}
	i := strings.LastIndexAny(v, " \t\n")
	return v[i+1:]
}

// updateCmpAt offers files and directories for an "@path" token typed at
// the end of the input. Directories keep completing (insert "dir/"); files
// complete with a trailing space.
func (a *App) updateCmpAt(v, tok string) {
	q := tok[1:]
	dirPart, prefix := "", strings.ToLower(q)
	if i := strings.LastIndex(q, "/"); i >= 0 {
		dirPart, prefix = q[:i], strings.ToLower(q[i+1:])
	}
	rel := dirPart
	if rel == "" {
		rel = "."
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	infos, err := a.sess.Be.ListDir(ctx, a.atAbs(rel))
	if err != nil {
		a.closeCmp()
		return
	}
	var dirs, files []cmdEntry
	for _, fi := range infos {
		n := fi.Name()
		if n == "." || n == ".." || strings.HasPrefix(n, ".") || n == "node_modules" {
			continue
		}
		if prefix != "" && !strings.HasPrefix(strings.ToLower(n), prefix) {
			continue
		}
		relPath := n
		if dirPart != "" {
			relPath = dirPart + "/" + n
		}
		if fi.IsDir() {
			dirs = append(dirs, cmdEntry{"@" + relPath, "directory", "@" + relPath + "/"})
		} else {
			files = append(files, cmdEntry{"@" + relPath, humanSize(fi.Size()), "@" + relPath + " "})
		}
	}
	all := append(dirs, files...) // directories first
	if len(all) > 50 {
		all = all[:50]
	}
	a.cmp.at = true
	a.cmp.start = len(v) - len(tok)
	a.setCmp(all)
}

func humanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/1048576)
	}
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
	a.cmp.at = false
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
	a.takeSel()
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return
	}
	e := a.cmp.list[a.cmp.sel]
	if a.cmp.at {
		// replace the trailing @token with the accepted path
		val := a.input.Value()
		if a.cmp.start <= len(val) {
			val = val[:a.cmp.start] + e.ins
			a.input.SetValue(val)
			a.input.SetCursor(utf8.RuneCountInString(val))
			a.resizeInput()
			a.updateCmp()
		}
		return
	}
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
// candidate (then enter should send instead of completing).
func (a *App) cmpSelectedExact() bool {
	if !a.cmp.on || len(a.cmp.list) == 0 {
		return true
	}
	name := a.cmp.list[a.cmp.sel].name
	in := strings.ToLower(strings.TrimSpace(a.input.Value()))
	if strings.EqualFold(in, name) {
		return true // argument already typed — enter sends
	}
	if a.cmp.at {
		return strings.EqualFold(lastToken(a.input.Value()), name)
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
