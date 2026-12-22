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

// renderToolResult shows a tool outcome compactly: one-line for short
// results, head+tail with a count for long output.
func renderToolResult(name string, res *tool.Result) string {
	if res == nil {
		return ""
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
	body := strings.Join(quoted, "\n")
	head := ""
	switch {
	case res.IsError:
		head = StyleErr.Render("  ✗ " + name)
	default:
		head = StyleToolOK.Render("  ✓ " + name)
	}
	if len(lines) > 14 {
		body = strings.Join(append([]string{"  "}, quoted[:10]...), "\n") +
			"\n" + StyleFaint.Render(fmt.Sprintf("  … %d more lines", len(lines)-14)) +
			"\n" + strings.Join(quoted[len(quoted)-4:], "\n")
	}
	return head + "\n" + body
}

var _ = context.Background
var _ = os.Stdout
