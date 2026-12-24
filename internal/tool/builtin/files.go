package builtin

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/larsn03/axolcode/internal/backend"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// ReadFile reads a text file with line numbers.
type ReadFile struct{ be backend.Backend }

func NewReadFile(be backend.Backend) *ReadFile { return &ReadFile{be: be} }

func (t *ReadFile) Name() string { return "read_file" }

func (t *ReadFile) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "read_file",
		Description: `Read a text file from the active host. Output is "line<TAB>content", 2000 lines max per call; continue with offset.`,
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":   map[string]any{"type": "string", "description": "File path (absolute or relative to project root)"},
				"offset": map[string]any{"type": "integer", "description": "First line, 1-based (default 1)"},
				"limit":  map[string]any{"type": "integer", "description": "Max lines (default 2000)"},
			},
			"required": []string{"path"},
		},
	}
}

func (t *ReadFile) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "path"), 100)
}
func (t *ReadFile) Mutating() bool { return false }

func (t *ReadFile) FilePath(req *tool.Request) string {
	return t.be.Abs(tool.GetString(req.Input, "path"))
}

func (t *ReadFile) Execute(ctx context.Context, req *tool.Request) tool.Result {
	path := t.be.Abs(tool.GetString(req.Input, "path"))
	if path == t.be.Abs("") {
		return tool.ErrResult("path is required")
	}
	info, err := t.be.Stat(ctx, path)
	if err != nil {
		return tool.ErrResult("file does not exist: %s", path)
	}
	if info.IsDir() {
		return tool.ErrResult("%s is a directory — list it with bash(ls) or glob", path)
	}
	data, err := t.be.ReadFile(ctx, path)
	if err != nil {
		return tool.ErrResult("%v", err)
	}
	if bytes.ContainsRune(data[:min(len(data), 8192)], 0) {
		return tool.ErrResult("binary file (%d bytes): %s", len(data), path)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	offset := tool.GetInt(req.Input, "offset", 1)
	limit := tool.GetInt(req.Input, "limit", 2000)
	if offset < 1 {
		offset = 1
	}
	if limit < 1 || limit > 2000 {
		limit = 2000
	}
	if offset > len(lines) {
		return tool.Result{Data: fmt.Sprintf("(file has %d lines; offset %d is past the end)", len(lines), offset)}
	}
	end := min(offset-1+limit, len(lines))
	var sb strings.Builder
	for i := offset - 1; i < end; i++ {
		fmt.Fprintf(&sb, "%6d\t%s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&sb, "(showing lines %d-%d of %d — continue with offset %d)\n", offset, end, len(lines), end+1)
	}
	return tool.Result{Data: tool.Cap(sb.String(), 60000)}
}

// WriteFile creates or replaces a file.
type WriteFile struct{ be backend.Backend }

func NewWriteFile(be backend.Backend) *WriteFile { return &WriteFile{be: be} }

func (t *WriteFile) Name() string { return "write_file" }

func (t *WriteFile) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "write_file",
		Description: "Create a new file or completely overwrite an existing one. For surgical changes to existing files prefer edit_file.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string"},
				"content": map[string]any{"type": "string", "description": "Full file content"},
			},
			"required": []string{"path", "content"},
		},
	}
}

func (t *WriteFile) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "path"), 100)
}
func (t *WriteFile) Mutating() bool { return true }

func (t *WriteFile) FilePath(req *tool.Request) string {
	return t.be.Abs(tool.GetString(req.Input, "path"))
}

func (t *WriteFile) Execute(ctx context.Context, req *tool.Request) tool.Result {
	path := t.be.Abs(tool.GetString(req.Input, "path"))
	content := tool.GetString(req.Input, "content")
	existed := t.be.Exists(ctx, path)
	if err := t.be.WriteFile(ctx, path, []byte(content)); err != nil {
		return tool.ErrResult("%v", err)
	}
	verb := "Created"
	if existed {
		verb = "Overwrote"
	}
	return tool.Result{Data: fmt.Sprintf("%s %s (%d bytes, %d lines)", verb, backend.Rel(t.be.ProjectDir(), path), len(content), strings.Count(content, "\n")+1)}
}

// EditFile applies exact-match edits to a file, all-or-nothing.
type EditFile struct{ be backend.Backend }

func NewEditFile(be backend.Backend) *EditFile { return &EditFile{be: be} }

func (t *EditFile) Name() string { return "edit_file" }

func (t *EditFile) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "edit_file",
		Description: "Apply one or more exact find-and-replace edits to an existing file in a single atomic step. Always read_file the file first and copy its exact current text (whitespace matters) into oldText. Every oldText must be unique in the file (or replace_all=true); keep each oldText minimal — never span large unchanged regions. Several disjoint edits to one file go in a single call. Edits apply in order; the file is only written if all succeed.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string"},
				"edits": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"old_text":    map[string]any{"type": "string", "description": "Exact text to find (with real indentation)"},
							"new_text":    map[string]any{"type": "string", "description": "Replacement text"},
							"replace_all": map[string]any{"type": "boolean", "description": "Replace every occurrence (default false)"},
						},
						"required": []string{"old_text", "new_text"},
					},
				},
			},
			"required": []string{"path", "edits"},
		},
	}
}

func (t *EditFile) Preview(req *tool.Request) string {
	return fmt.Sprintf("%s (%d edits)", tool.FirstLine(tool.GetString(req.Input, "path"), 80), len(tool.GetMaps(req.Input, "edits")))
}
func (t *EditFile) Mutating() bool { return true }

func (t *EditFile) FilePath(req *tool.Request) string {
	return t.be.Abs(tool.GetString(req.Input, "path"))
}

func (t *EditFile) Execute(ctx context.Context, req *tool.Request) tool.Result {
	path := t.be.Abs(tool.GetString(req.Input, "path"))
	edits := tool.GetMaps(req.Input, "edits")
	if len(edits) == 0 {
		return tool.ErrResult("edits is required (array of {old_text, new_text})")
	}
	data, err := t.be.ReadFile(ctx, path)
	if err != nil {
		return tool.ErrResult("cannot read %s: %v (files must be read before editing)", path, err)
	}
	content := string(data)
	applied := 0
	for i, e := range edits {
		old, _ := e["old_text"].(string)
		new, _ := e["new_text"].(string)
		replaceAll, _ := e["replace_all"].(bool)
		if old == "" {
			return tool.ErrResult("edit %d: old_text is empty — use write_file to create files", i+1)
		}
		n := strings.Count(content, old)
		switch {
		case n == 0:
			return tool.ErrResult("edit %d: old_text not found in %s. Read the file and copy the exact text (indentation matters).\nWanted:\n%s", i+1, path, tool.Cap(old, 400))
		case n > 1 && !replaceAll:
			return tool.ErrResult("edit %d: old_text matches %d places in %s — add surrounding context or set replace_all", i+1, n, path)
		}
		if replaceAll {
			content = strings.ReplaceAll(content, old, new)
		} else {
			content = strings.Replace(content, old, new, 1)
		}
		applied++
	}
	if err := t.be.WriteFile(ctx, path, []byte(content)); err != nil {
		return tool.ErrResult("%v", err)
	}
	return tool.Result{Data: fmt.Sprintf("Applied %d edit(s) to %s", applied, backend.Rel(t.be.ProjectDir(), path))}
}
