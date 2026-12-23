package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// replayTranscript rebuilds the visible transcript of a resumed session —
// user prompts, markdown answers with their thinking blocks, and tool
// calls with their results — so the chat reads exactly as it was left.

func (a *App) replayTranscript() {
	msgs := a.sess.Msgs()
	if len(msgs) == 0 {
		return
	}
	// tool results live in their own messages; index them by call id
	results := map[string]tool.Result{}
	for _, m := range msgs {
		if m.Role == provider.RoleTool {
			results[m.CallID] = tool.Result{Data: m.Text, IsError: m.IsError}
		}
	}
	w := max(a.w-10, 40)
	for _, m := range msgs {
		switch m.Role {
		case provider.RoleUser:
			a.sections = append(a.sections, section{
				head: StylePrompt.Render("❯ ") + StyleUser.Render(chipMentions(truncateLines(m.Text, 20))),
			})
		case provider.RoleAssistant:
			if m.Text != "" || m.Thinking != "" {
				a.sections = append(a.sections, section{kind: "md", raw: m.Text, think: m.Thinking})
			}
			for _, c := range m.Calls {
				head := fmt.Sprintf("%s %s %s",
					StylePrompt.Render("⚡"), StyleToolName.Render(c.Name),
					StyleDim.Render(truncate(oneLine(c.Args), w-lipgloss.Width(c.Name)-6)))
				sec := section{kind: "tool", head: head}
				if res, ok := results[c.ID]; ok {
					h, body := renderToolOutcome(c.Name, &res)
					sec.head += "\n" + h
					sec.body = body
				}
				a.sections = append(a.sections, sec)
			}
		}
	}
	if len(a.sections) > 300 {
		a.sections = a.sections[len(a.sections)-300:]
	}
	a.sections = append(a.sections, section{head: StyleFaint.Render("— end of restored transcript —")})
	a.refresh()
}

// oneLine squashes args JSON onto a single dim line.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return s
}
