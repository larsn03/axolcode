package agentcore

import (
	"context"
	"fmt"
	"strings"

	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/session"
	"github.com/larsn03/axolcode/internal/tool"
)

const compactSystem = `You compress the history of an agentic terminal assistant into a handoff summary the same assistant will continue from. Write terse bullet points, no prose flourishes, under 500 words. Required sections:

## Task
What the user asked for (their words where decisive).
## Done
Actions completed, files changed (paths), commands run and their outcomes.
## State
Current repo/session state: what works, what fails, exact error messages worth keeping.
## Open
Pending todos, unresolved questions, promises made to the user.
## Details
Identifiers, URLs, versions, file paths, config values that the continuation must keep exact.`

// Compact summarizes the older half of the conversation and rewrites the
// transcript. Messages from the last plain user message onward are kept
// verbatim so tool_use/tool_result pairs never split.
func (s *Session) Compact(ctx context.Context, focus string, onEvent func(Event)) error {
	s.mu.Lock()
	msgs := s.msgs
	s.mu.Unlock()

	keep := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == provider.RoleUser && msgs[i].CallID == "" {
			keep = i
			break
		}
	}
	if keep == 0 {
		return fmt.Errorf("nothing to compact (conversation is still short)")
	}
	old := msgs[:keep]

	prov, ref, spec := s.smallProvider()
	opts := s.requestOptions(spec)
	opts.Model = lastSegment(ref)

	var tr strings.Builder
	for _, m := range old {
		label := string(m.Role)
		if m.Role == provider.RoleTool {
			label = "tool_result"
		}
		text := m.Text
		lim := 1200
		if m.Role == provider.RoleTool {
			lim = 300
		}
		if len(text) > lim {
			text = text[:lim] + " […]"
		}
		fmt.Fprintf(&tr, "[%s] %s\n", label, text)
		for _, c := range m.Calls {
			fmt.Fprintf(&tr, "[%s → %s] %s\n", label, c.Name, tool.Cap(c.Args, 300))
		}
	}
	prompt := tr.String()
	if todos := s.Todos(); len(todos) > 0 {
		prompt += "\n\nLive todo list (carry it over):\n" + builtinRender(todos)
	}
	if focus != "" {
		prompt += "\n\nThe user asked to especially keep in mind: " + focus
	}

	summary, err := prov.Complete(ctx, compactSystem, prompt, opts)
	if err != nil {
		return err
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return fmt.Errorf("summary model returned empty text")
	}

	// Rebuild: single summary message + the kept tail.
	tail := msgs[keep:]
	s.mu.Lock()
	replaced := len(old)
	s.msgs = append([]provider.Msg{{
		Role: provider.RoleUser,
		Text: fmt.Sprintf("[Context compacted: %d earlier messages were replaced by this summary]\n\n%s", replaced, summary),
	}}, tail...)
	s.ctxUsed = s.estimateLocked()
	s.mu.Unlock()

	if s.Store != nil {
		_ = s.Store.Append(&session.Record{Type: "meta", Meta: &map[string]any{
			"compact": true, "replaced": replaced, "summary": summary,
		}})
	}
	onEvent(Event{Kind: EvCompact, Text: summary})
	return nil
}

func lastSegment(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// ContextReport powers the /context command.
func (s *Session) ContextReport() (used, window int, perTool map[string]int, sys int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	perTool = map[string]int{}
	for _, sc := range s.Reg.Schemas() {
		perTool[sc.Name] = (40 + len(sc.Name) + len(sc.Description)) / 4
	}
	sys = len(s.lastSystem) / 4
	total := sys
	for _, sc := range perTool {
		total += sc
	}
	for _, m := range s.msgs {
		total += len(m.Text) / 4
		for _, c := range m.Calls {
			total += (60 + len(c.Args)) / 4
		}
	}
	return s.ctxUsed, s.ContextWindow(), perTool, sys
}
