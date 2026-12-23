package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/muesli/reflow/wordwrap"

	"github.com/larsn03/axolcode/internal/tool"
)

// renderMarkdown converts completed assistant markdown to styled terminal
// text. Falls back to plain text on renderer errors.
func renderMarkdown(s string, width int) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithWordWrap(max(width-2, 40)),
		glamour.WithStandardStyle("dark"),
	)
	if err != nil {
		return s
	}
	out, err := r.Render(s)
	if err != nil {
		return s
	}
	return strings.TrimSpace(out)
}

// renderToolOutcome splits a tool result into the always-visible status line
// and the collapsible output body (ctrl+o).
func renderToolOutcome(name string, res *tool.Result) (head, body string) {
	if res == nil {
		return "", ""
	}
	if res.IsError {
		head = StyleErr.Render("  ✗ " + name)
	} else {
		head = StyleToolOK.Render("  ✓ " + name)
	}
	out := strings.TrimRight(res.Data, "\n")
	if out == "" {
		out = "(no output)"
	}
	lines := strings.Split(out, "\n")
	quoted := make([]string, 0, len(lines))
	for _, l := range lines {
		quoted = append(quoted, "  "+l)
	}
	body = strings.Join(quoted, "\n")
	if len(lines) > 14 {
		body = strings.Join(append([]string{"  "}, quoted[:10]...), "\n") +
			"\n" + StyleFaint.Render(fmt.Sprintf("  … %d more lines", len(lines)-14)) +
			"\n" + strings.Join(quoted[len(quoted)-4:], "\n")
	}
	return head, body
}

// styleThinkBlock renders a reasoning trace in a visually distinct voice:
// italic violet, prefixed so it cannot be confused with answer text. The
// body is pre-wrapped to the terminal width so every continuation line
// keeps its "│ " prefix — one unbroken margin bar.
func styleThinkBlock(s string, w int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	inner := max(w-6, 20)
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			lines = append(lines, thinkStyle.Render("  │"))
			continue
		}
		for _, wl := range strings.Split(wordwrap.String(l, inner), "\n") {
			lines = append(lines, thinkStyle.Render("  │ "+wl))
		}
	}
	return thinkHead.Render("  ◦ thinking") + "\n" + strings.Join(lines, "\n")
}

// chipMentions decorates @-references inside user message lines: the raw
// "@report.pdf" becomes a compact violet "⛁ report.pdf" chip, pi-style.
// Only the rendering changes — expansion still reads the raw text.
func chipMentions(text string) string {
	return reAtMention.ReplaceAllStringFunc(text, func(m string) string {
		sm := reAtMention.FindStringSubmatch(m)
		if sm == nil {
			return m
		}
		return strings.TrimSuffix(m, "@"+sm[1]) + mentionChip.Render("⛁ "+sm[1])
	})
}

// shortPath abbreviates a project dir for the status bar: home becomes ~,
// over-long paths keep their tail.
func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if p == home {
			return "~"
		}
		if strings.HasPrefix(p, home+"/") {
			p = "~" + p[len(home):]
		}
	}
	r := []rune(p)
	if len(r) > 34 {
		r = append([]rune("…"), r[len(r)-33:]...)
	}
	return string(r)
}

func boolWord(b bool) string {
	if b {
		return "shown"
	}
	return "hidden"
}

var _ = context.Background
var _ = os.Stdout
