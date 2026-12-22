package hooks

import (
	"context"
	"testing"

	"github.com/larsn03/axolcode/internal/config"
)

func TestPreToolUseBlockAndContext(t *testing.T) {
	r := New(map[string][]config.Hook{
		PreToolUse: {{Matcher: "bash", Command: "exit 2"}},
	})
	o := r.Run(context.Background(), PreToolUse, "bash", map[string]any{"command": "ls"})
	if !o.Blocked {
		t.Fatal("exit 2 must block PreToolUse")
	}
	if o.Executed != 1 {
		t.Fatalf("want 1 executed, got %d", o.Executed)
	}

	r2 := New(map[string][]config.Hook{
		PostToolUse: {{Command: `printf '{"additionalContext":"sidecar says hi"}'`}},
	})
	o2 := r2.Run(context.Background(), PostToolUse, "read_file", nil)
	if o2.Extra == "" {
		t.Fatalf("additionalContext not picked up: %+v", o2)
	}

	r3 := New(map[string][]config.Hook{
		PreToolUse: {{Matcher: "write_file", Command: "exit 2"}},
	})
	if o3 := r3.Run(context.Background(), PreToolUse, "bash", nil); o3.Blocked {
		t.Fatal("matcher must skip non-matching tools")
	}
}

func TestHookFailureIsNotFatal(t *testing.T) {
	r := New(map[string][]config.Hook{PreToolUse: {{Command: "exit 7"}}})
	if o := r.Run(context.Background(), PreToolUse, "bash", nil); o.Blocked {
		t.Fatal("only exit code 2 blocks")
	}
}
