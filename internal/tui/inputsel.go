package tui

// Input-field selection: the transcript can be mouse-selected (select.go);
// this file gives the same to the prompt: ctrl+left/right jump words,
// shift+arrows mark characters, ctrl+shift+arrows mark words, and dragging
// in the input marks text and copies it on release.
//
// The bubbles textarea has no selection concept, so the mark lives here as
// (anchor, caret) rune offsets over the raw value, and the highlight is
// painted onto textarea's own View() output. For that mapping to line up
// exactly, wrapIdx mirrors textarea's word wrap down to its quirk of
// parking spaces at the ends of wrapped rows.

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	runewidth "github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

// wrapIdx mirrors bubbles/textarea.wrap (v1.0.1) rune for rune, but each
// column of each wrapped row carries the index of the source rune shown
// there (-1 = padding past the end of the value).
func wrapIdx(runes []rune, width int) [][]int {
	type seg struct {
		r  []rune
		ix []int
	}
	var (
		lines   = []seg{{}}
		word    []rune
		wordIx  []int
		row     int
		spaces  int
		spaceAt int
	)
	add := func(s *seg, rs []rune, ixs []int) {
		s.r = append(s.r, rs...)
		s.ix = append(s.ix, ixs...)
	}
	addSpaces := func(s *seg, n, at int) {
		for j := 0; j < n; j++ {
			idx := at + j
			if idx >= len(runes) {
				idx = -1
			}
			s.r = append(s.r, ' ')
			s.ix = append(s.ix, idx)
		}
	}

	for i, r := range runes {
		if unicode.IsSpace(r) {
			if spaces == 0 {
				spaceAt = i
			}
			spaces++
		} else {
			word = append(word, r)
			wordIx = append(wordIx, i)
		}

		if spaces > 0 { //nolint:nestif
			if uniseg.StringWidth(string(lines[row].r))+uniseg.StringWidth(string(word))+spaces > width {
				row++
				lines = append(lines, seg{})
				add(&lines[row], word, wordIx)
				addSpaces(&lines[row], spaces, spaceAt)
			} else {
				add(&lines[row], word, wordIx)
				addSpaces(&lines[row], spaces, spaceAt)
			}
			spaces = 0
			word, wordIx = nil, nil
		} else if len(word) > 0 {
			lastCharLen := runewidth.RuneWidth(word[len(word)-1])
			if uniseg.StringWidth(string(word))+lastCharLen > width {
				if len(lines[row].r) > 0 {
					row++
					lines = append(lines, seg{})
				}
				add(&lines[row], word, wordIx)
				word, wordIx = nil, nil
			}
		}
	}

	if uniseg.StringWidth(string(lines[row].r))+uniseg.StringWidth(string(word))+spaces >= width {
		lines = append(lines, seg{})
		add(&lines[row+1], word, wordIx)
		addSpaces(&lines[row+1], spaces, spaceAt)
		lines[row+1].r = append(lines[row+1].r, ' ')
		lines[row+1].ix = append(lines[row+1].ix, -1)
	} else {
		add(&lines[row], word, wordIx)
		addSpaces(&lines[row], spaces, spaceAt)
		lines[row].r = append(lines[row].r, ' ')
		lines[row].ix = append(lines[row].ix, -1)
	}

	out := make([][]int, len(lines))
	for i, s := range lines {
		out[i] = s.ix
	}
	return out
}

// inRow is one wrapped display row of the input, mapped back to source runes.
type inRow struct {
	before  int // global rune offset where this logical line starts
	lineLen int // runes in the logical line
	ix      []int
}

func (r inRow) offAt(col int) int {
	if col < 0 || col >= len(r.ix) || r.ix[col] < 0 {
		return r.before + r.lineLen
	}
	return r.before + r.ix[col]
}

func inputRows(ta textarea.Model) []inRow {
	w := ta.Width()
	if w < 4 {
		w = 4
	}
	var rows []inRow
	before := 0
	for _, ln := range strings.Split(ta.Value(), "\n") {
		rr := []rune(ln)
		for _, ix := range wrapIdx(rr, w) {
			rows = append(rows, inRow{before: before, lineLen: len(rr), ix: ix})
		}
		before += len(rr) + 1
	}
	if len(rows) == 0 {
		rows = append(rows, inRow{})
	}
	return rows
}

// inputVisible returns the wrapped rows plus the first visible one (the
// textarea scrolls long input vertically; the guess below is exact unless
// the input overflows its 6-row cap).
func inputVisible(ta textarea.Model) ([]inRow, int) {
	rows := inputRows(ta)
	h := ta.Height()
	if h <= 0 || len(rows) <= h {
		return rows, 0
	}
	base := 0
	for i, ln := range strings.Split(ta.Value(), "\n") {
		if i >= ta.Line() {
			break
		}
		base += len(wrapIdx([]rune(ln), ta.Width()))
	}
	cr := base + ta.LineInfo().RowOffset
	return rows, max(0, min(cr-(h-1), len(rows)-h))
}

// inputCaret is the caret's rune offset in the raw value.
func inputCaret(ta textarea.Model) int {
	lines := strings.Split(ta.Value(), "\n")
	li := min(ta.Line(), len(lines)-1)
	info := ta.LineInfo()
	col := min(info.StartColumn+info.ColumnOffset, len([]rune(lines[li])))
	before := 0
	for i := 0; i < li; i++ {
		before += len([]rune(lines[i])) + 1
	}
	return before + col
}

// inputSetCaret parks the caret at a rune offset of the raw value.
func inputSetCaret(ta *textarea.Model, off int) {
	value := ta.Value()
	lines := strings.Split(value, "\n")
	li, col, acc := len(lines)-1, 0, 0
	for i, ln := range lines {
		rl := len([]rune(ln))
		if off <= acc+rl {
			li, col = i, off-acc
			break
		}
		acc += rl + 1
	}
	for ta.Line() < li {
		ta.CursorDown()
	}
	for ta.Line() > li {
		ta.CursorUp()
	}
	ta.SetCursor(min(col, len([]rune(lines[li]))))
}

// ---- app-level mark state ----

func (a *App) clearInSel() { a.iAnchor, a.iLive = -1, false }

func (a *App) inSelRange() (lo, hi int) {
	c := inputCaret(a.input)
	if a.iAnchor < 0 {
		return c, c
	}
	return min(a.iAnchor, c), max(a.iAnchor, c)
}

func (a *App) inSelText() string {
	lo, hi := a.inSelRange()
	if hi <= lo {
		return ""
	}
	return string([]rune(a.input.Value())[lo:hi])
}

// takeSel deletes the marked range (typing replaces it) and leaves the
// caret at the seam. false = nothing was marked.
func (a *App) takeSel() bool {
	lo, hi := a.inSelRange()
	if a.iAnchor < 0 || hi <= lo {
		a.iAnchor = -1
		return false
	}
	r := []rune(a.input.Value())
	a.input.SetValue(string(r[:lo]) + string(r[hi:]))
	inputSetCaret(&a.input, lo)
	a.iAnchor = -1
	return true
}

// inTopRow locates the first prompt row. The permanent bottom bar (status
// elements + shortcut hints) sits BELOW the input; the transient
// statusLine() above it exists only while it has text.
func (a *App) inTopRow() int {
	n := a.h - 2 - a.input.Height()
	if a.status != "" || !a.pinned {
		n-- // transient status line occupies the row above the input
	}
	return n
}

// inPosAt maps a screen cell to a caret rune offset inside the input.
func (a *App) inPosAt(x, y int) (int, bool) {
	if a.picker != nil || a.perm != nil || a.question != nil {
		return 0, false
	}
	h := a.input.Height()
	r := y - a.inTopRow()
	if a.iLive { // dragging: clamp instead of dropping events over status/footer
		r = max(0, min(r, h-1))
		x = max(x, 2)
	}
	if r < 0 || r >= h {
		return 0, false
	}
	rows, vis := inputVisible(a.input)
	ri := min(vis+r, len(rows)-1)
	return rows[ri].offAt(x - 2 /* "❯ " */), true
}

// paintInputSel overlays the mark onto textarea's own view output.
func (a *App) paintInputSel(view string) string {
	lo, hi := a.inSelRange()
	if a.iAnchor < 0 || hi <= lo {
		return view
	}
	rows, vis := inputVisible(a.input)
	lines := strings.Split(view, "\n")
	for i := range lines {
		ri := vis + i
		if ri >= len(rows) {
			break
		}
		rw := rows[ri]
		if lo >= rw.before+rw.lineLen || hi <= rw.before {
			continue
		}
		l, r := -1, -1
		for c := range rw.ix {
			if off := rw.offAt(c); off >= lo && off < hi {
				if l < 0 {
					l = c
				}
				r = c + 1
			}
		}
		if l >= 0 {
			lines[i] = paintRange(lines[i], l, r)
		}
	}
	return strings.Join(lines, "\n")
}

// inFeed dispatches a synthetic key to the textarea (word jumps and
// selection extensions ride the widget's own bindings, so the app and the
// widget never disagree about where words begin).
func (a *App) inFeed(t tea.KeyType, alt bool) tea.Cmd {
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(tea.KeyMsg{Type: t, Alt: alt})
	a.resizeInput()
	return cmd
}
