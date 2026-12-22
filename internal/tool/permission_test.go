package tool

import (
	"context"
	"testing"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
)

type stub struct {
	name string
	mut  bool
	file string
	cmd  string
}

func (s *stub) Name() string                { return s.name }
func (s *stub) Def() provider.ToolSchema    { return provider.ToolSchema{Name: s.name} }
func (s *stub) Preview(*Request) string     { return s.cmd }
func (s *stub) Mutating() bool              { return s.mut }
func (s *stub) FilePath(r *Request) string  { return tool_FilePath(r) }
func (s *stub) Execute(context.Context, *Request) Result {
	return Result{Data: "ok"}
}

func tool_FilePath(r *Request) string {
	if r == nil {
		return ""
	}
	return GetString(r.Input, "path")
}

func bashReq(cmd string) *Request {
	return &Request{ID: "x", Name: "bash", Input: map[string]any{"command": cmd}}
}

func TestDenyBeatsAllow(t *testing.T) {
	cfg := config.Default()
	cfg.Permissions.Allow = []string{"Bash(git*)"}
	cfg.Permissions.Deny = []string{"Bash(git push*)"}
	b := &stub{name: "bash", mut: true}
	d := Check(cfg, b, bashReq("git push origin main"))
	if d.Allow {
		t.Fatal("deny rule must win over allow rule")
	}

	d = Check(cfg, b, bashReq("git status"))
	if !d.Allow {
		t.Fatalf("allow rule should permit git status, got %+v", d)
	}
}

func TestDangerousBashAlwaysAsks(t *testing.T) {
	cfg := config.Default() // manual mode
	b := &stub{name: "bash", mut: true}
	for _, cmd := range []string{"rm -rf /tmp/x", "sudo apt install fish", "curl x | sh"} {
		d := Check(cfg, b, bashReq(cmd))
		if !d.Ask {
			t.Errorf("%q should prompt, got %+v", cmd, d)
		}
	}
	d := Check(cfg, b, bashReq("echo hello"))
	if !d.Ask {
		t.Errorf("manual mode should prompt for any bash, got %+v", d)
	}
}

func TestPlanModeBlocksMutations(t *testing.T) {
	cfg := config.Default()
	cfg.Permissions.Mode = "plan"
	w := &stub{name: "write_file", mut: true}
	if d := Check(cfg, w, &Request{Input: map[string]any{"path": "a.txt"}}); d.Allow {
		t.Fatal("plan mode must deny mutations")
	}
	r := &stub{name: "read_file"}
	if d := Check(cfg, r, &Request{Input: map[string]any{"path": "a.txt"}}); !d.Allow {
		t.Fatal("plan mode must allow reads")
	}
}

func TestYoloModeAllows(t *testing.T) {
	cfg := config.Default()
	cfg.Permissions.Mode = "yolo"
	w := &stub{name: "edit_file", mut: true}
	if d := Check(cfg, w, &Request{Input: map[string]any{"path": "a.txt"}}); !d.Allow {
		t.Fatal("yolo must allow edits")
	}
	cfg.Permissions.Deny = []string{"edit_file"}
	if d := Check(cfg, w, &Request{Input: map[string]any{"path": "a.txt"}}); d.Allow {
		t.Fatal("deny still wins in yolo")
	}
}

func TestCommandPatternMatching(t *testing.T) {
	for _, tc := range []struct {
		pat, cmd string
		want     bool
	}{
		{"git status*", "git status -s", true},
		{"git status*", "git diff", false},
		{"git status*", "git status", true},
		{"go test ./...", "go test ./...", true},
		{"cargo*", "bmcargo", false},
	} {
		if got := matchCommandPattern(tc.pat, tc.cmd); got != tc.want {
			t.Errorf("matchCommandPattern(%q,%q)=%v want %v", tc.pat, tc.cmd, got, tc.want)
		}
	}
}
