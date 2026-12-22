// Package builtin registers AxolCode's built-in tools.
package builtin

import (
	"context"
	"fmt"
	"time"

	"github.com/larsn03/axolcode/internal/backend"
	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// Bash runs a shell command on the active backend (local or SSH).
type Bash struct {
	be  backend.Backend
	cfg *config.Config
}

func NewBash(be backend.Backend, cfg *config.Config) *Bash { return &Bash{be: be, cfg: cfg} }

func (b *Bash) Name() string { return "bash" }

func (b *Bash) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "bash",
		Description: "Run a shell command in the project directory on the active host and return combined stdout+stderr. Multi-line scripts, pipes and heredocs are fine. Prefer dedicated tools over heavy find/grep use. Set run_in_background for long builds; poll with bash_output.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":           map[string]any{"type": "string", "description": "Shell command (bash) to run"},
				"dir":               map[string]any{"type": "string", "description": "Working directory (default: project root)"},
				"timeout_seconds":   map[string]any{"type": "integer", "description": "Max runtime; killed on expiry"},
				"run_in_background": map[string]any{"type": "boolean", "description": "Start detached; read later with bash_output"},
				"description":       map[string]any{"type": "string", "description": "Short imperative note, e.g. 'Compile project'"},
			},
			"required": []string{"command"},
		},
	}
}

func (b *Bash) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "command"), 120)
}
func (b *Bash) Mutating() bool                { return true }
func (b *Bash) FilePath(*tool.Request) string { return "" }

func (b *Bash) Execute(ctx context.Context, req *tool.Request) tool.Result {
	command := tool.GetString(req.Input, "command")
	if command == "" {
		return tool.ErrResult("command is required")
	}
	dir := tool.GetString(req.Input, "dir")
	if dir != "" {
		dir = b.be.Abs(dir)
	}
	timeout := time.Duration(tool.GetInt(req.Input, "timeout_seconds", b.cfg.Agent.BashTimeoutSeconds)) * time.Second
	maxTO := time.Duration(b.cfg.Agent.BashMaxTimeoutSeconds) * time.Second
	if timeout > maxTO {
		timeout = maxTO
	}

	if tool.GetBool(req.Input, "run_in_background") {
		id, err := StartBackground(ctx, b.be, dir, command, timeout)
		if err != nil {
			return tool.ErrResult("%v", err)
		}
		return tool.Result{Data: fmt.Sprintf("Started background task %s. Read output with bash_output(task=%q).", id, id)}
	}

	out, err := b.be.Run(ctx, dir, command, timeout)
	if err != nil {
		return tool.ErrResult("bash: %v", err)
	}
	data := out.Combined
	if out.TimedOut {
		data += fmt.Sprintf("\n[command killed after %s]", timeout)
	} else if out.ExitCode != 0 {
		data += fmt.Sprintf("\n[exit code %d]", out.ExitCode)
	}
	data = tool.Cap(data, b.cfg.Agent.OutputCharLimit)
	if data == "" {
		data = "(no output)"
	}
	return tool.Result{Data: data, IsError: out.ExitCode != 0 && !out.TimedOut}
}

// BashOutput reads accumulated output of a background task.
type BashOutput struct{}

func NewBashOutput() *BashOutput { return &BashOutput{} }

func (b *BashOutput) Name() string { return "bash_output" }

func (b *BashOutput) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "bash_output",
		Description: "Return new output of a background bash task started with bash(run_in_background=true); reports completion state.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task": map[string]any{"type": "string", "description": "Task id returned by bash"},
			},
			"required": []string{"task"},
		},
	}
}

func (b *BashOutput) Preview(req *tool.Request) string {
	return "read task " + tool.GetString(req.Input, "task")
}
func (b *BashOutput) Mutating() bool                { return false }
func (b *BashOutput) FilePath(*tool.Request) string { return "" }

func (b *BashOutput) Execute(ctx context.Context, req *tool.Request) tool.Result {
	id := tool.GetString(req.Input, "task")
	data, done, exit, ok := ReadBackground(id)
	if !ok {
		return tool.ErrResult("unknown task %q (tasks live for one session)", id)
	}
	status := "running"
	if done {
		status = fmt.Sprintf("finished, exit code %d", exit)
	}
	if data == "" {
		data = "(no new output)"
	}
	return tool.Result{Data: fmt.Sprintf("[%s]\n%s", status, tool.Cap(data, 30000))}
}

func (b *BashOutput) KillTask(id string) string {
	if StopBackground(id) {
		return "Task " + id + " killed."
	}
	return "Task " + id + " not running (already finished or unknown)."
}
