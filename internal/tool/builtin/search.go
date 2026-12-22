package builtin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/backend"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// Glob finds files by doublestar pattern.
type Glob struct{ be backend.Backend }

func NewGlob(be backend.Backend) *Glob { return &Glob{be: be} }

func (t *Glob) Name() string { return "glob" }

func (t *Glob) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "glob",
		Description: `Find files below a directory matching a doublestar pattern ("**/*.go", "cmd/**/main.go"). Returns paths relative to the search root, most recent first-ish, capped at 200.`,
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string"},
				"path":    map[string]any{"type": "string", "description": "Search root (default: project root)"},
			},
			"required": []string{"pattern"},
		},
	}
}

func (t *Glob) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "pattern"), 100)
}
func (t *Glob) Mutating() bool               { return false }
func (t *Glob) FilePath(*tool.Request) string { return "" }

func (t *Glob) Execute(ctx context.Context, req *tool.Request) tool.Result {
	pattern := tool.GetString(req.Input, "pattern")
	if pattern == "" {
		return tool.ErrResult("pattern is required")
	}
	dir := t.be.Abs(tool.GetStringDefault(req.Input, "path", t.be.ProjectDir()))
	matches, err := t.be.Glob(ctx, dir, pattern, 200)
	if err != nil {
		return tool.ErrResult("%v", err)
	}
	if len(matches) == 0 {
		return tool.Result{Data: fmt.Sprintf("No files match %q under %s", pattern, backend.Rel(t.be.ProjectDir(), dir))}
	}
	out := fmt.Sprintf("%d file(s) under %s:\n", len(matches), backend.Rel(t.be.ProjectDir(), dir))
	out += strings.Join(matches, "\n")
	if len(matches) >= 200 {
		out += "\n(truncated at 200 — narrow the pattern)"
	}
	return tool.Result{Data: out}
}

// Grep searches file contents using ripgrep (or grep as fallback) on the
// active host.
type Grep struct{ be backend.Backend }

func NewGrep(be backend.Backend) *Grep { return &Grep{be: be} }

func (t *Grep) Name() string { return "grep" }

func (t *Grep) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "grep",
		Description: "Search file contents with a regex on the active host. output_mode: content (matches with line numbers), files_with_matches, or count. Respects .gitignore when ripgrep is available.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern":      map[string]any{"type": "string", "description": "Regex (ripgrep syntax)"},
				"path":         map[string]any{"type": "string", "description": "File or directory to search (default project root)"},
				"glob":         map[string]any{"type": "string", "description": "Filter files, e.g. \"*.go\""},
				"output_mode":  map[string]any{"type": "string", "enum": []string{"content", "files_with_matches", "count"}},
				"i":            map[string]any{"type": "boolean", "description": "Case-insensitive"},
				"context":      map[string]any{"type": "integer", "description": "Context lines around matches (content mode)"},
				"head_limit":   map[string]any{"type": "integer", "description": "Max output lines (default 200)"},
			},
			"required": []string{"pattern"},
		},
	}
}

func (t *Grep) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "pattern"), 100)
}
func (t *Grep) Mutating() bool               { return false }
func (t *Grep) FilePath(*tool.Request) string { return "" }

func (t *Grep) Execute(ctx context.Context, req *tool.Request) tool.Result {
	pattern := tool.GetString(req.Input, "pattern")
	if pattern == "" {
		return tool.ErrResult("pattern is required")
	}
	pathArg := tool.GetString(req.Input, "path")
	if pathArg == "" {
		pathArg = "."
	} else {
		pathArg = quoteShell(t.be.Abs(pathArg))
	}
	mode := tool.GetStringDefault(req.Input, "output_mode", "content")
	limit := tool.GetInt(req.Input, "head_limit", 200)
	glob := tool.GetString(req.Input, "glob")
	ctxLines := tool.GetInt(req.Input, "context", 0)

	opt := ""
	if tool.GetBool(req.Input, "i") {
		opt += " -i"
	}
	if glob != "" {
		opt += " --glob " + quoteShell(glob)
	}
	switch mode {
	case "files_with_matches":
		script := fmt.Sprintf(`if command -v rg >/dev/null 2>&1; then rg -l%s %s %s; else grep -rl%s -e %s %s; fi | head -n %d`,
			opt, patternFlag(pattern), pathArg, opt, pattern, pathArg, limit)
		return t.run(ctx, req, script)
	case "count":
		script := fmt.Sprintf(`if command -v rg >/dev/null 2>&1; then rg -c%s %s %s; else grep -rc%s -e %s %s; fi | head -n %d`,
			opt, patternFlag(pattern), pathArg, opt, pattern, pathArg, limit)
		return t.run(ctx, req, script)
	default:
		rflags, gflags := "", opt
		if ctxLines > 0 {
			rflags += fmt.Sprintf(" -C %d", ctxLines)
			gflags += fmt.Sprintf(" -A %d -B %d", ctxLines, ctxLines)
		}
		script := fmt.Sprintf(`if command -v rg >/dev/null 2>&1; then rg -n --no-heading%s%s %s %s; else grep -rn%s %s %s; fi | head -n %d`,
			opt, rflags, patternFlag(pattern), pathArg, gflags, patternFlag(pattern), pathArg, limit)
		return t.run(ctx, req, script)
	}
}

func patternFlag(p string) string { return quoteShell(p) }

func (t *Grep) run(ctx context.Context, req *tool.Request, script string) tool.Result {
	dir := t.be.Abs(tool.GetStringDefault(req.Input, "path", ""))
	out, err := t.be.Run(ctx, dir, script, 60*time.Second)
	if err != nil {
		return tool.ErrResult("%v", err)
	}
	data := strings.TrimSpace(out.Combined)
	if data == "" {
		return tool.Result{Data: "No matches found."}
	}
	return tool.Result{Data: tool.Cap(data, 40000)}
}

func quoteShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
