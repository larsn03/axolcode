package tui

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/larsn03/axolcode/internal/config"
)

// pi-style paste handling: a drop of text never floods the input. Long
// text and links collapse into a small chip; paths to real files become
// @-mentions (documents and images ride along). Chips expand into their
// full content only in the message that gets sent — the transcript keeps
// the tidy one-liner.

const pasteChipRuneLen = 20 // a KeyRunes burst this long is a paste, not typing

var (
	rePasteChip = regexp.MustCompile(`\[pasted #(\d+)\]`)
	reLinkChip  = regexp.MustCompile(`\[link #(\d+)\]`)
)

func (a *App) insertPaste(raw string) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return
	}
	// a bare path to an existing file turns straight into an @-mention —
	// chip-sized in the input, real content in the message.
	if !strings.ContainsAny(text, " \n") &&
		(strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~") || strings.HasPrefix(text, "./")) {
		if fi, err := os.Stat(config.ExpandHome(text)); err == nil && !fi.IsDir() {
			a.input.InsertString(" @" + text)
			a.resizeInput()
			return
		}
	}
	a.pasteN++
	if a.pastes == nil {
		a.pastes = map[int]string{}
	}
	if isURL(text) {
		a.pastes[a.pasteN] = text
		a.input.InsertString(fmt.Sprintf(" [link #%d]", a.pasteN))
		a.resizeInput()
		return
	}
	a.pastes[a.pasteN] = raw
	a.input.InsertString(fmt.Sprintf(" [pasted #%d]", a.pasteN))
	a.resizeInput()
}

// expandPastes swaps chips for their content right before sending.
func (a *App) expandPastes(text string) string {
	if len(a.pastes) == 0 {
		return text
	}
	expand := func(re *regexp.Regexp) {
		text = re.ReplaceAllStringFunc(text, func(m string) string {
			sm := re.FindStringSubmatch(m)
			if sm == nil {
				return m
			}
			var n int
			if _, err := fmt.Sscanf(sm[1], "%d", &n); err != nil {
				return m
			}
			if v, ok := a.pastes[n]; ok {
				return v
			}
			return m
		})
	}
	expand(rePasteChip)
	expand(reLinkChip)
	return text
}

func isURL(s string) bool {
	if strings.ContainsAny(s, " \n\t") {
		return false
	}
	if strings.HasPrefix(s, "www.") {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
