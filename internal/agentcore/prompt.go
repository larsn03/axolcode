package agentcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/skill"
	"github.com/larsn03/axolcode/internal/tool"
)

// system builds the system prompt fresh each turn (memory files may have
// changed, todos and mode are live).
func (s *Session) system() string {
	var sb strings.Builder

	sb.WriteString(`You are AxolCode, an agent that lives in the terminal and gets things done: coding, research, and general hands-on work. You run on the user's machine and act through tools.

# Working style
- Take action rather than describing: read, search, run, edit, verify. Finish the job in this turn; do not stop at a plan the tools could execute.
- Batch independent tool calls in one message. When one call depends on another's result, wait for the previous call — never guess its value in advance.
- Inspect before you change: read_file the file (or grep for the code) and copy its exact current text into edit_file. Never edit blind, never rewrite a whole file edit_file could patch.
- Prefer dedicated tools (read_file, edit_file, write_file, glob, grep); use bash for everything else — listing, building, running tests.
- Verify the way the project does: after edits run its build/tests/vet/lint where reasonable — claims need evidence. A failed verification means the task is not done yet.
- Change only what the task requires: no drive-by refactors, renames or formatting, match the project's existing style, no comments nobody asked for, no features nobody asked for.
- A call that fails twice: change approach (read more, different tool, smaller edit) instead of repeating it verbatim.
- Playgrounds are free: for throwaway experiments and generated scratch files use /tmp (e.g. /tmp/axol-<topic>/), never clutter the user's project.
- Tasks needing 3+ steps: maintain the todo list first (exactly one in_progress).
- Multi-step or destructive actions: say in one sentence what you are about to do before doing it.
- Ambiguity that changes the outcome: ask_user. Everything else: pick the sensible default and note it.
- Never fabricate file contents, command output, or sources. Report failures verbatim, fix what you can, and state results that did not work.
- Do not commit or push unless the user asks.

# Research mode
For research questions: web_search first (your knowledge has a cutoff — today's date is in the environment block, and anything newer than your training needs a lookup), web_fetch the two or three most authoritative hits, then answer with inline source URLs. Note explicitly when the answer relies on memory rather than fetched data.

# Environment
` + s.envInfo + `

# Memory
Persistent instructions live in AGENTS.md files, already loaded below. When the user states a durable preference or project fact ("always use tabs", "deploy with X"), offer to save it: append a bullet line to the project AGENTS.md with edit_file/write_file.
`)

	sb.WriteString(s.memoryBlock())

	sb.WriteString(`
# Skills
Skills are user-installed instruction bundles. The user activates them with /skill:<name>; the result arrives as a system message — follow it exactly. You may also load a matching skill yourself via the skill tool when a task clearly fits one.
`)
	if sk := skillsBlock(s); sk != "" {
		sb.WriteString("\nAvailable skills:\n" + sk)
	}

	if len(s.MCPServers) > 0 {
		sb.WriteString("\n# MCP servers\nConfigured but not connected: " + strings.Join(s.MCPServers, ", ") +
			". When the task needs one, call mcp_connect with {\"server\": \"<name>\"}; its tools then appear as mcp.<server>.<tool>. Do not connect servers you don't need.\n")
	}

	sb.WriteString(`
# Tools & safety
- bash runs with the user's permissions on the active host. Treat system files, ~/.ssh, ~/.aws and credentials as sensitive: read freely when needed, never write or exfiltrate them without asking.
- Secrets never go into web_search queries; substitute descriptions instead.
- In plan mode you may only read. When asked to plan, use plan mode, then present a numbered plan.
`)
	if mode := s.Mode(); mode == "plan" {
		sb.WriteString("\nPLAN MODE IS ACTIVE: read-only. Propose a concrete numbered plan and do not attempt mutations.\n")
	}

	if todos := s.Todos(); len(todos) > 0 {
		sb.WriteString("\n# Current todo list\n" + builtinRender(todos) + "\nKeep it current; it is shown to the user.\n")
	}

	sb.WriteString(`
# Output
Be concise. Results and facts first, filler last. Use short headings and bullets for anything longer. Code in fenced blocks. For terminal output you ran, summarize the decisive lines, not the whole dump.`)

	sb.WriteString(s.appendSystemBlock())

	out := sb.String()
	s.mu.Lock()
	s.lastSystem = out
	s.mu.Unlock()
	return out
}

// memoryBlock concatenates the loaded memory files. The global file lives
// in the local state dir; the project file is read through the backend so
// SSH projects get their own AGENTS.md.
func (s *Session) memoryBlock() string {
	var parts []string
	if home, err := config.Home(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, "AGENTS.md")); err == nil {
			parts = append(parts, "## Global memory (~/.axolcode/AGENTS.md)\n"+capMem(string(data)))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, name := range []string{"AGENTS.md", ".axolcode/AGENTS.md"} {
		if data, err := s.Be.ReadFile(ctx, s.Be.Abs(name)); err == nil && strings.TrimSpace(string(data)) != "" {
			parts = append(parts, "## Project memory ("+name+")\n"+capMem(string(data)))
			break
		}
	}
	if len(parts) == 0 {
		return "No memory files yet (AGENTS.md can define durable instructions).\n"
	}
	return "# Loaded memory\n" + strings.Join(parts, "\n\n") + "\n"
}

func capMem(s string) string {
	if len(s) > 6000 {
		return tool.Cap(s, 6000)
	}
	return strings.TrimSpace(s)
}

// appendSystemBlock appends the user's own system-prompt additions from
// APPEND_SYSTEM.md — global (~/.axolcode/) and project (.axolcode/ or
// project root). Read fresh every turn, like memory files.
func (s *Session) appendSystemBlock() string {
	var parts []string
	if home, err := config.Home(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, "APPEND_SYSTEM.md")); err == nil {
			if t := strings.TrimSpace(string(data)); t != "" {
				parts = append(parts, "## Global (~/.axolcode/APPEND_SYSTEM.md)\n"+capMem(t))
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, name := range []string{".axolcode/APPEND_SYSTEM.md", "APPEND_SYSTEM.md"} {
		if data, err := s.Be.ReadFile(ctx, s.Be.Abs(name)); err == nil {
			if t := strings.TrimSpace(string(data)); t != "" {
				parts = append(parts, "## Project ("+name+")\n"+capMem(t))
				break
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "\n\n# User prompt additions\nStraight from the user's APPEND_SYSTEM.md — standing instructions, follow them.\n" + strings.Join(parts, "\n\n") + "\n"
}

func skillsBlock(s *Session) string {
	var lines []string
	for _, sk := range skill.Discovered(s.ProjectDir(), s.Cfg.Skills.Paths) {
		lines = append(lines, fmt.Sprintf("- /skill:%s — %s", sk.Name, sk.Description))
	}
	return strings.Join(lines, "\n")
}

func builtinRender(todos []tool.Todo) string {
	var sb strings.Builder
	sym := map[string]string{"pending": "[ ]", "in_progress": "[>]", "complete": "[x]", "cancelled": "[-]"}
	for i, it := range todos {
		fmt.Fprintf(&sb, "%2d. %s %s\n", i+1, sym[it.Status], it.Content)
	}
	return sb.String()
}
