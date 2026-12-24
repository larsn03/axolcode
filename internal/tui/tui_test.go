package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Every line of a thinking block — including wrapped continuations — must
// carry the │ margin and stay inside the terminal width.
func TestStyleThinkBlockWrapsWithMargin(t *testing.T) {
	long := strings.Repeat("alpha beta gamma ", 40)
	got := styleThinkBlock(long, 60)
	lines := strings.Split(got, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected wrapping, got %d lines", len(lines))
	}
	for i, l := range lines {
		plain := ansi.Strip(l)
		if utf8.RuneCountInString(plain) > 60 {
			t.Errorf("line %d over width: %q", i, plain)
		}
		if i == 0 {
			if !strings.HasPrefix(plain, "  ◦ thinking") {
				t.Errorf("missing header: %q", plain)
			}
			continue
		}
		if plain != "  │" && !strings.HasPrefix(plain, "  │ ") {
			t.Errorf("line %d lost its margin: %q", i, plain)
		}
	}
}

func TestMouseLeakFilter(t *testing.T) {
	leaks := []string{
		"<65;18;5M", "<65;18;5m", "[<65;18;5M", "\x1b[<65;18;5M",
		"65;18;5M", "[M abcdef", ";18;5M",
	}
	for _, s := range leaks {
		if !reMouseLeak.MatchString(s) {
			t.Errorf("leak not matched: %q", s)
		}
	}
	keeps := []string{"a", "[", "<", "<3", "@", "enter", "ctrl+t", "1;2", "3"}
	for _, s := range keeps {
		if reMouseLeak.MatchString(s) {
			t.Errorf("real key eaten: %q", s)
		}
	}
}

func TestSelLogic(t *testing.T) {
	styled := "\x1b[38;2;1;2;3mhello world\x1b[0m done"
	a := &App{iAnchor: -1, vlines: []string{styled, "second line here", "third"}}
	a.selFrom, a.selTo = vpPos{0, 6}, vpPos{1, 6}
	if got := a.selectionText(); got != "world done\nsecond" {
		t.Fatalf("multi-line got %q", got)
	}
	a.selFrom, a.selTo = vpPos{1, 6}, vpPos{0, 6}
	if got := a.selectionText(); got != "world done\nsecond" {
		t.Fatalf("reversed got %q", got)
	}
	a.selFrom, a.selTo = vpPos{0, 0}, vpPos{2, 5}
	if got := a.selectionText(); got != "hello world done\nsecond line here\nthird" {
		t.Fatalf("span got %q", got)
	}
	painted := overlaySelect(a.vlines, vpPos{0, 0}, vpPos{0, 5})
	// raw inverse is injected and survives embedded resets on any line
	a1 := strings.Index(painted[0], "\x1b[7m")
	a2 := strings.Index(painted[0], "\x1b[27m")
	if a1 < 0 || a2 < 0 || a2 < a1 || !strings.Contains(painted[0][a1:a2], "hello") {
		t.Fatalf("overlay %q", painted[0])
	}
	if painted[1] != a.vlines[1] || painted[2] != a.vlines[2] {
		t.Fatal("overlay leaked to other lines")
	}
	a.selFrom, a.selTo = vpPos{0, 3}, vpPos{0, 3}
	if a.selectionText() != "" {
		t.Fatal("click should not copy")
	}
}
