package tool

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/larsn03/axolcode/internal/config"
)

// Decision is the outcome of permission evaluation before the gate asks the
// user (Allow/Deny decided; Ask means "prompt me").
type Decision struct {
	Allow       bool
	Ask         bool
	Reason      string
	SuggestRule string // rule the user may want to persist with "always allow"
}

// dangerousBash lists command patterns that always require confirmation.
var dangerousBash = regexp.MustCompile(
	"(?:^|[\\s;&|`(])(?:" +
		"sudo\\s|rm\\s+-[a-z]*[rf]|mkfs\\.|dd\\s+if=|>[[:space:]]*/dev/sd|" +
		"chmod\\s+-R\\s+777|chown\\s+-R|" +
		"shutdown|reboot|systemctl\\s+(stop|disable)|" +
		"git\\s+push\\s+--force|git\\s+reset\\s+--hard|" +
		"[|]\\s*(?:ba)?sh\b|" +
		"npm\\s+publish|docker\\s+system\\s+prune" +
		")")

// Check evaluates config rules and mode for one call.
func Check(cfg *config.Config, t Tool, req *Request) Decision {
	name := t.Name()
	fp := t.FilePath(req)
	cmd := ""
	if name == "bash" {
		cmd = strings.Join(strings.Fields(GetString(req.Input, "command")), " ")
	}

	// deny rules win over everything
	for _, rule := range cfg.Permissions.Deny {
		if matchRule(rule, name, fp, cmd) {
			return Decision{Allow: false, Reason: "denied by rule " + rule}
		}
	}
	// explicit ask rules force a prompt even in permissive modes
	for _, rule := range cfg.Permissions.Ask {
		if matchRule(rule, name, fp, cmd) {
			return Decision{Ask: true, Reason: "ask rule " + rule, SuggestRule: suggestRule(t, req)}
		}
	}
	// allow rules skip the prompt
	for _, rule := range cfg.Permissions.Allow {
		if matchRule(rule, name, fp, cmd) {
			return Decision{Allow: true, Reason: "allowed by rule " + rule}
		}
	}

	switch cfg.Permissions.Mode {
	case "yolo":
		return Decision{Allow: true}
	case "plan":
		if t.Mutating() {
			return Decision{Reason: "plan mode is read-only", Allow: false}
		}
		return Decision{Allow: true}
	case "accept_edits":
		if t.Mutating() && strings.HasPrefix(name, "edit_") {
			return Decision{Allow: true}
		}
		if !t.Mutating() && name != "bash" {
			return Decision{Allow: true} // reads, search, fetch
		}
		if name == "bash" && dangerousBash.MatchString(cmd) {
			return Decision{Ask: true, Reason: "dangerous command", SuggestRule: suggestRule(t, req)}
		}
		if name == "bash" {
			return Decision{Allow: true}
		}
		return Decision{Ask: true, Reason: "mutation needs approval", SuggestRule: suggestRule(t, req)}
	}

	// manual mode
	if name == "bash" && dangerousBash.MatchString(cmd) {
		return Decision{Ask: true, Reason: "dangerous command", SuggestRule: suggestRule(t, req)}
	}
	if !t.Mutating() && name != "ask_user" {
		return Decision{Allow: true}
	}
	return Decision{Ask: true, Reason: "approval required", SuggestRule: suggestRule(t, req)}
}

// matchRule handles "Bash", "Bash(git status*)", "edit_file(src/**)", plain
// globs for paths, and bare command prefixes.
func matchRule(rule, toolName, filePath, command string) bool {
	rule = strings.TrimSpace(rule)
	base := rule
	pat := ""
	if i := strings.Index(rule, "("); i >= 0 && strings.HasSuffix(rule, ")") {
		base, pat = rule[:i], rule[i+1:len(rule)-1]
	}
	if !strings.EqualFold(base, toolName) {
		return false
	}
	if pat == "" {
		return true
	}
	if toolName == "bash" || command != "" {
		return matchCommandPattern(pat, command)
	}
	if filePath != "" {
		ok, err := doublestar.Match(pat, filePath)
		if err == nil && ok {
			return true
		}
		// also try basename and relative-ish suffix matching
		if ok, _ := doublestar.Match(pat, filepath.Base(filePath)); ok {
			return true
		}
	}
	return false
}

// matchCommandPattern: "git status*" matches commands starting with the
// words; leading '*' allows any prefix.
func matchCommandPattern(pat, command string) bool {
	pat = strings.TrimSpace(pat)
	command = strings.TrimSpace(command)
	if pat == "" || pat == "*" {
		return true
	}
	if strings.HasSuffix(pat, "*") {
		prefix := strings.TrimSpace(strings.TrimSuffix(pat, "*"))
		if prefix == "" {
			return true
		}
		return command == prefix || strings.HasPrefix(command, prefix+" ")
	}
	return command == pat
}

// suggestRule proposes an "always allow" rule for this call.
func suggestRule(t Tool, req *Request) string {
	switch t.Name() {
	case "bash":
		fields := strings.Fields(GetString(req.Input, "command"))
		if len(fields) == 0 {
			return "Bash(*)"
		}
		take := 1
		if len(fields) > 1 && strings.HasPrefix(fields[1], "-") == false &&
			(fields[0] == "git" || fields[0] == "go" || fields[0] == "docker" || fields[0] == "gh") {
			take = 2
		}
		return fmt.Sprintf("Bash(%s*)", strings.Join(fields[:take], " "))
	default:
		fp := t.FilePath(req)
		if fp == "" {
			return t.Name() + "(*)"
		}
		dir := filepath.Dir(fp)
		return fmt.Sprintf("%s(%s/**)", t.Name(), dir)
	}
}
