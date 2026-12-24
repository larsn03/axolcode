package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func newTA(w int, v string) textarea.Model {
	ta := textarea.New()
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.SetWidth(w)
	ta.SetValue(v)
	ta.SetHeight(6)
	ta.Focus()
	return ta
}

func TestInputCaretRoundTrip(t *testing.T) {
	ta := newTA(40, "one two three")
	if got := inputCaret(ta); got != 13 {
		t.Fatalf("caret after SetValue: %d", got)
	}
	// ctrl+right dispatches alt+right inside the textarea
	ta, _ = ta.Update(tea.KeyMsg{Type: tea.KeyRight, Alt: true})
	if got := inputCaret(ta); got != 13 {
		t.Fatalf("caret at end: %d", got)
	}
	ta, _ = ta.Update(tea.KeyMsg{Type: tea.KeyLeft, Alt: true})
	if got := inputCaret(ta); got != 8 {
		t.Fatalf("word jump caret: %d", got)
	}

	ml := newTA(40, "ab\ncdefg\nh")
	for _, off := range []int{0, 1, 2, 3, 6, 10} { // 10 = end
		inputSetCaret(&ml, off)
		if got := inputCaret(ml); got != off {
			t.Fatalf("setCaret %d → %d", off, got)
		}
	}
	inputSetCaret(&ml, 10)
	if ml.Line() != 2 {
		t.Fatalf("line at end: %d", ml.Line())
	}
}

func TestWrapIdxKeepsEveryRune(t *testing.T) {
	v := []rune("hello brave new world this wraps at ten")
	var seen = make(map[int]int)
	for w := range [8]int{} {
		rows := wrapIdx(v, w+4)
		for _, row := range rows {
			for _, idx := range row {
				if idx >= 0 {
					seen[idx]++
				}
			}
		}
		for idx, n := range seen {
			if n != 1 {
				t.Fatalf("width %d: rune %d appears %d times", w+4, idx, n)
			}
		}
		if len(seen) != len(v) {
			t.Fatalf("width %d: %d/%d runes placed", w+4, len(seen), len(v))
		}
		seen = make(map[int]int)
	}
}

func TestInputMarkTakeAndPaint(t *testing.T) {
	a := &App{iAnchor: -1, h: 24}
	a.input = newTA(40, "hello world")
	a.iAnchor = 0
	inputSetCaret(&a.input, 5)
	if lo, hi := a.inSelRange(); lo != 0 || hi != 5 {
		t.Fatalf("range %d..%d", lo, hi)
	}
	if a.inSelText() != "hello" {
		t.Fatalf("sel text %q", a.inSelText())
	}
	// the mark must show up as raw inverse on the widget's own view
	painted := a.paintInputSel(a.input.View())
	i := strings.Index(painted, "\x1b[7m")
	j := strings.Index(painted, "\x1b[27m")
	if i < 0 || j < 0 || j < i || !strings.Contains(painted[i:j], "hello") {
		t.Fatalf("paint %q", ansi.Strip(painted))
	}
	if !a.takeSel() {
		t.Fatal("takeSel false")
	}
	if a.input.Value() != " world" || a.iAnchor != -1 {
		t.Fatalf("after take %q anchor %d", a.input.Value(), a.iAnchor)
	}
	if got := inputCaret(a.input); got != 0 {
		t.Fatalf("caret after take: %d", got)
	}
}

func TestInputPosAt(t *testing.T) {
	a := &App{iAnchor: -1, h: 24, w: 80}
	a.input = newTA(77, "copy me please")
	a.input.SetHeight(1)
	// row 0 of the input block, col 2 = first glyph → caret before 'c'
	off, ok := a.inPosAt(2, a.inTopRow())
	if !ok || off != 0 {
		t.Fatalf("pos at start: %d %v", off, ok)
	}
	off, _ = a.inPosAt(6, a.inTopRow()) // over 'y' (col 5 → x=7? careful: x-2 = cell col)
	if off != 4 {
		t.Logf("x=6 lands on %d (cell col 4)", off)
	}
	off, _ = a.inPosAt(4, a.inTopRow()) // cell col 2 = 'p'
	if off != 2 {
		t.Fatalf("pos at 'py': %d", off)
	}
	// beyond the end of the row → end of the line
	off, _ = a.inPosAt(200, a.inTopRow())
	if off != 14 {
		t.Fatalf("pos past end: %d", off)
	}
}

func TestPromptHistory(t *testing.T) {
	t.Setenv("AXOLCODE_HOME", t.TempDir())
	a := &App{input: newTA(76, ""), iAnchor: -1, hIdx: -1, w: 76, h: 24}
	if a.histStep(-1) {
		t.Fatal("empty history must not handle up")
	}
	a.pushHistory("one alpha")
	a.pushHistory("two beta")
	a.pushHistory("two beta") // consecutive dup folds
	a.pushHistory("/resume")  // slash commands are not prompts
	if len(a.hist) != 2 || a.hist[1] != "two beta" {
		t.Fatalf("hist %q", a.hist)
	}
	a.input.SetValue("")
	a.hIdx = -1
	for _, want := range []string{"two beta", "one alpha", "one alpha"} {
		if !a.histStep(-1) || a.input.Value() != want {
			t.Fatalf("up: %q want %q", a.input.Value(), want)
		}
	}
	if !a.histStep(1) || a.input.Value() != "two beta" {
		t.Fatalf("down: %q", a.input.Value())
	}
	if !a.histStep(1) || a.input.Value() != "" {
		t.Fatalf("fresh: %q", a.input.Value())
	}
	if a.hist[0] == "" {
		t.Fatal("history untouched")
	}
	a2 := &App{input: newTA(76, "typed"), iAnchor: -1, hIdx: -1, hist: []string{"z"}, w: 76, h: 24}
	if a2.histStep(-1) {
		t.Fatal("non-empty input keeps the caret on duty")
	}
	if got := loadHistory(); len(got) != 2 || got[1] != "two beta" {
		t.Fatalf("reload %q", got)
	}
}
