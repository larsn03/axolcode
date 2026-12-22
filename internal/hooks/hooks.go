// Package hooks runs user-defined shell hooks on agent lifecycle events.
//
// Hooks receive a JSON payload on stdin and AXOL_HOOK_* environment
// variables. For PreToolUse a hook can block a call with exit code 2 (the
// stderr text becomes the reason) or with JSON stdout:
// {"decision":"block","reason":"..."}. PostToolUse hooks may return
// {"additionalContext":"..."} which is appended to the tool result.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/config"
)

// Event names.
const (
	PreToolUse  = "pre_tool_use"
	PostToolUse = "post_tool_use"
	SessionEnd  = "session_end"
)

// Runner executes configured hooks.
type Runner struct {
	events map[string][]config.Hook
}

func New(cfg map[string][]config.Hook) *Runner {
	if cfg == nil {
		cfg = map[string][]config.Hook{}
	}
	return &Runner{events: cfg}
}

func (r *Runner) Enabled() bool { return len(r.events) > 0 }

// Outcome aggregates what the matching hooks said.
type Outcome struct {
	Blocked  bool
	Reason   string
	Extra    string // additionalContext to append to tool results
	Executed int
}

func matches(matcher, toolName string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	for _, m := range strings.Split(matcher, "|") {
		if strings.EqualFold(strings.TrimSpace(m), toolName) {
			return true
		}
	}
	return false
}

// Run fires all hooks registered for the event (toolName may be "").
func (r *Runner) Run(ctx context.Context, event, toolName string, input map[string]any) Outcome {
	var o Outcome
	hooks := r.events[event]
	if len(hooks) == 0 {
		return o
	}
	payload := map[string]any{
		"hook_event_name": event,
		"tool_name":       toolName,
		"tool_input":      input,
		"cwd":             os.Getenv("PWD"),
	}
	data, _ := json.Marshal(payload)
	for _, h := range hooks {
		if event != SessionEnd && !matches(h.Matcher, toolName) {
			continue
		}
		timeout := time.Duration(h.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		cctx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(cctx, "sh", "-c", expandTilde(h.Command))
		cmd.Stdin = bytes.NewReader(data)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		cmd.Env = append(os.Environ(),
			"AXOL_HOOK_EVENT="+event, "AXOL_HOOK_TOOL="+toolName)
		err := cmd.Run()
		cancel()
		o.Executed++
		out := strings.TrimSpace(stdout.String())
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 2 && event == PreToolUse {
				o.Blocked = true
				o.Reason = strings.TrimSpace(stderr.String())
				if o.Reason == "" {
					o.Reason = "blocked by hook " + h.Command
				}
				return o // blocking short-circuits
			}
			continue // hook errors never break the agent
		}
		if out == "" {
			continue
		}
		var parsed struct {
			Decision          string `json:"decision"`
			Reason            string `json:"reason"`
			AdditionalContext string `json:"additionalContext"`
		}
		if json.Unmarshal([]byte(out), &parsed) == nil {
			if event == PreToolUse && strings.EqualFold(parsed.Decision, "block") {
				o.Blocked = true
				o.Reason = parsed.Reason
				if o.Reason == "" {
					o.Reason = "blocked by hook"
				}
				return o
			}
			if event == PostToolUse && parsed.AdditionalContext != "" {
				o.Extra += "\n[hook] " + parsed.AdditionalContext
			}
		}
	}
	return o
}

func expandTilde(s string) string {
	if s == "~" || strings.HasPrefix(s, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return h + strings.TrimPrefix(s, "~")
		}
	}
	return s
}

// Close is a no-op kept for symmetry.
func (r *Runner) Close() error { return nil }

var _ = fmt.Sprintf
