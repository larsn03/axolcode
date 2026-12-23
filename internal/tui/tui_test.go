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
