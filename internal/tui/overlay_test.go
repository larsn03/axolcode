package tui

import (
	"strings"
	"testing"

	"github.com/larsn03/axolcode/internal/tool"
)

func TestOverlayReverseSurvivesResets(t *testing.T) {
	out := renderMarkdown("This is the **assistant answer** with `code` inline and more words after it", 90)
	lines := strings.Split(out, "\n")
	for _, gl := range lines {
		mark := strings.Index(gl, "answer")
		if mark < 0 {
			continue
		}
		p := overlaySelect([]string{gl}, vpPos{0, mark}, vpPos{0, mark + 10})[0]
		t.Logf("RAW    %q", gl)
		t.Logf("PAINT  %q", p)
		if !strings.Contains(p, "\x1b[7m") && !strings.Contains(p, ";7m") && !strings.Contains(p, "7;") {
			t.Logf("VERDICT: no reverse video emitted for markdown line")
		}
		break
	}
	// tool head for comparison
	head, _ := renderToolOutcome("write_file", &tool.Result{Data: "saved ok"})
	if i := strings.Index(head, "write_file"); i >= 0 {
		t.Logf("TOOL   %q", overlaySelect([]string{head}, vpPos{0, i}, vpPos{0, i + 6})[0])
	}
}
