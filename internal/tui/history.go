package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/larsn03/axolcode/internal/config"
)

// Sent prompts are remembered across restarts in the state dir. ↑ with an
// empty input steps back through them, ↓ steps forward again to a fresh
// prompt. Editing a recalled prompt detaches from the history; the next ↑
// starts over from the newest entry.

const histMax = 200

func histPath() string {
	home, err := config.Home()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "history.jsonl")
}

func loadHistory() []string {
	path := histPath()
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		var s string
		if json.Unmarshal([]byte(ln), &s) == nil && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	if len(out) > histMax {
		out = out[len(out)-histMax:]
	}
	return out
}

// pushHistory remembers one sent prompt. Slash commands and empty text are
// skipped, consecutive duplicates fold together, and the file is rewritten
// whole — at most histMax JSON lines, so it stays cheap.
func (a *App) pushHistory(s string) {
	a.hIdx = -1
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "/") {
		return
	}
	if n := len(a.hist); n > 0 && a.hist[n-1] == s {
		return
	}
	a.hist = append(a.hist, s)
	if len(a.hist) > histMax {
		a.hist = a.hist[len(a.hist)-histMax:]
	}
	var sb strings.Builder
	for _, e := range a.hist {
		if j, err := json.Marshal(e); err == nil {
			sb.Write(j)
			sb.WriteByte('\n')
		}
	}
	if path := histPath(); path != "" {
		_ = os.WriteFile(path, []byte(sb.String()), 0o600)
	}
}

// histStep walks the remembered prompts: dir -1 = older, +1 = newer. Up
// from an empty input starts browsing at the newest entry; down past the
// newest leaves a fresh empty prompt. Returns false when the key should
// fall through to the textarea (caret moves inside non-empty input).
func (a *App) histStep(dir int) bool {
	if len(a.hist) == 0 {
		return false
	}
	if dir < 0 && a.hIdx < 0 {
		if a.input.Value() != "" {
			return false
		}
		a.hIdx = len(a.hist) // "one past newest": next up = newest entry
	}
	if a.hIdx < 0 {
		return false
	}
	ni := a.hIdx + dir
	if ni > len(a.hist) {
		return true // fresh prompt already showing
	}
	if ni < 0 {
		return true // stay on the oldest entry
	}
	a.hIdx = ni
	if ni == len(a.hist) {
		a.input.SetValue("")
	} else {
		a.input.SetValue(a.hist[ni])
	}
	a.iAnchor = -1
	a.closeCmp()
	a.resizeInput()
	a.refresh()
	return true
}
