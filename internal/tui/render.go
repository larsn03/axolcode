package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/glamour"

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
// italic violet, prefixed so it cannot be confused with answer text.
func styleThinkBlock(s string) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = thinkStyle.Render("  │ " + l)
	}
	return thinkHead.Render("  ◦ thinking") + "\n" + strings.Join(lines, "\n")
}

func boolWord(b bool) string {
	if b {
		return "shown"
	}
	return "hidden"
}

var _ = context.Background
var _ = os.Stdout
