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
func (a *App) vpTop() int { return lipgloss.Height(a.header()) + 1 }

// vpCell maps a screen mouse cell to a transcript position; ok=false when
// the point is outside the transcript (status bar, input, …).
func (a *App) vpCell(x, y int) (vpPos, bool) {
	top := a.vpTop()
	if y < top || y >= top+a.viewport.Height {
		return vpPos{}, false
	}
	line := a.viewport.YOffset + (y - top)
	if line < 0 || line >= len(a.vlines) {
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
func overlaySelect(lines []string, from, to vpPos) []string {
	out := make([]string, len(lines))
	copy(out, lines)
	for i := range out {
		lo, hi, on := selColRange(out[i], i, from, to)
		if !on {
			continue
		}
		pre := ansi.Truncate(out[i], lo, "")
		mid := ansi.Truncate(ansi.TruncateLeft(out[i], lo, ""), hi-lo, "")
		post := ansi.TruncateLeft(out[i], hi, "")
		out[i] = pre + selectStyle.Render(mid) + post
	}
	return out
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
