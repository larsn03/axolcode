package tui

// mouse text selection: the app captures the mouse for wheel-scrolling,
// which normally kills the terminal's native drag-select. so we do it
// ourselves: press starts a selection, drag extends it (rendered as an
// inverse band across the transcript), release copies the picked text to
// the system clipboard. plain clicking on the transcript clears it.

import (
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// vpPos is a cell in the transcript's wrapped content grid.
type vpPos struct{ line, col int }

// vpTop is the screen row where the transcript viewport begins (0-based).
// The view is header + "\n" + viewport: the header itself is one line, so
// the viewport starts right below it. Counting the separator twice put
// every selection a row above the cursor.
func (a *App) vpTop() int { return lipgloss.Height(a.header()) }

// vpCell maps a screen mouse cell to a transcript position. Strict mode
// (press) requires a real hit; clamp mode (drag/release) lets the pointer
// wander over the status bar or past the edges, snapping the selection to
// the nearest transcript line so drags never stick.
func (a *App) vpCell(x, y int, clampV bool) (vpPos, bool) {
	top := a.vpTop()
	inside := y >= top && y < top+a.viewport.Height
	if !inside && !clampV {
		return vpPos{}, false
	}
	if !inside && (a.selFrom.line < 0 || len(a.vlines) == 0) {
		return vpPos{}, false
	}
	if y < top {
		y = top
	}
	if y >= top+a.viewport.Height {
		y = top + a.viewport.Height - 1
	}
	line := a.viewport.YOffset + (y - top)
	if line < 0 {
		line = 0
	}
	if line >= len(a.vlines) {
		line = len(a.vlines) - 1
	}
	if line < 0 {
		return vpPos{}, false
	}
	if x < 0 {
		x = 0
	}
	return vpPos{line, x}, true
}

// normalizedSel orders the two corners and tells us if anything is picked.
func (a *App) normalizedSel() (from, to vpPos, ok bool) {
	from, to = a.selFrom, a.selTo
	if to.line < from.line || (to.line == from.line && to.col < from.col) {
		from, to = to, from
	}
	ok = to.line > from.line || to.col > from.col
	return
}

// selColRange is the selected column window on a content line.
func selColRange(line string, i int, from, to vpPos) (lo, hi int, on bool) {
	if i < from.line || i > to.line {
		return 0, 0, false
	}
	lo, hi = 0, ansi.StringWidth(line)
	if i == from.line {
		lo = from.col
	}
	if i == to.line && to.col < hi {
		hi = to.col
	}
	if lo > hi {
		lo = hi
	}
	return lo, hi, hi > lo
}

// overlaySelect paints the selection inverse on a copy of the lines.
// lipgloss.Render is no good here: rendered markdown is a parade of
// \x1b[0m resets, and the first one wipes the reverse attribute, so only
// plainly-styled lines (thinking, tool heads) ever showed a highlight.
// Injecting the raw inverse and re-asserting it after every reset keeps
// every line lit — SGR color changes alone never clear reverse.
func overlaySelect(lines []string, from, to vpPos) []string {
	out := make([]string, len(lines))
	copy(out, lines)
	for i := range out {
		lo, hi, on := selColRange(out[i], i, from, to)
		if !on {
			continue
		}
		out[i] = paintRange(out[i], lo, hi)
	}
	return out
}

// paintRange inverse-videoes columns [lo,hi) of a styled line: raw inverse,
// re-asserted after every embedded reset (color-only SGR never clears it).
func paintRange(s string, lo, hi int) string {
	pre := ansi.Truncate(s, lo, "")
	mid := ansi.Truncate(ansi.TruncateLeft(s, lo, ""), hi-lo, "")
	mid = "\x1b[7m" + strings.ReplaceAll(mid, "\x1b[0m", "\x1b[0m\x1b[7m") + "\x1b[27m"
	post := ansi.TruncateLeft(s, hi, "")
	return pre + mid + post
}

// selectionText returns the plain text under the selection.
func (a *App) selectionText() string {
	from, to, ok := a.normalizedSel()
	if !ok {
		return ""
	}
	var parts []string
	for i := from.line; i <= to.line && i < len(a.vlines); i++ {
		lo, hi, on := selColRange(a.vlines[i], i, from, to)
		part := ""
		if on {
			part = strings.TrimRight(ansi.Strip(ansi.Truncate(ansi.TruncateLeft(a.vlines[i], lo, ""), hi-lo, "")), " ")
		}
		parts = append(parts, part)
	}
	return strings.Trim(strings.Join(parts, "\n"), "\n")
}

// clearSel drops any visible selection.
func (a *App) clearSel() bool {
	if !a.selShown && !a.selLive {
		return false
	}
	a.selShown, a.selLive = false, false
	a.selFrom, a.selTo = vpPos{}, vpPos{}
	return true
}

// copiedMsg reports the result of a clipboard copy.
type copiedMsg struct{ n int }

func copyClipCmd(s string) tea.Cmd {
	return func() tea.Msg {
		for _, c := range []*exec.Cmd{
			exec.Command("wl-copy"),
			exec.Command("xclip", "-selection", "clipboard"),
			exec.Command("xsel", "--clipboard", "--input"),
		} {
			if !toolExists(c.Path) {
				continue
			}
			c.Stdin = strings.NewReader(s)
			if err := c.Run(); err == nil {
				return copiedMsg{n: len([]rune(s))}
			}
		}
		return copiedMsg{n: -1}
	}
}
