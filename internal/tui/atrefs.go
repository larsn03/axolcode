package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// @-mentions: "@some/path" typed anywhere at a word boundary pulls the
// file (or directory listing) into the message the model actually sees.
// The transcript keeps the raw mention; the model gets a bounded excerpt
// and the path, so it can read_file the rest.

var reAtMention = regexp.MustCompile(`(?:^|\s)@([^\s,.;:!?"')\]}]{1,300})`)

const (
	atFileBudget  = 16000 // chars of content per file
	atTotalBudget = 60000 // chars across all mentions in one message
	atDirEntries  = 80
)

func (a *App) expandAt(text string) string {
	seen := map[string]bool{}
	var paths []string
	for _, m := range reAtMention.FindAllStringSubmatch(text, -1) {
		p := m[1]
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return text
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var sb strings.Builder
	total := 0
	for _, p := range paths {
		if total >= atTotalBudget {
			fmt.Fprintf(&sb, "[@%s omitted — attachment budget reached]\n", p)
			continue
		}
		abs := a.sess.Be.Abs(p)
		fi, err := a.sess.Be.Stat(ctx, abs)
		if err != nil {
			fmt.Fprintf(&sb, "[@%s not found]\n", p)
			continue
		}
		if fi.IsDir() {
			names, err := a.sess.Be.ListDir(ctx, abs)
			if err != nil {
				fmt.Fprintf(&sb, "[@%s: %v]\n", p, err)
				continue
			}
			var ls []string
			for i, e := range names {
				if i >= atDirEntries {
					ls = append(ls, fmt.Sprintf("… (%d more entries)", len(names)-atDirEntries))
					break
				}
				suffix := ""
				if e.IsDir() {
					suffix = "/"
				}
				ls = append(ls, e.Name()+suffix)
			}
			block := fmt.Sprintf("<dir path=%q>\n%s\n</dir>\n", p, strings.Join(ls, "\n"))
			sb.WriteString(block)
			total += len(block)
			continue
		}
		data, err := a.sess.Be.ReadFile(ctx, abs)
		if err != nil {
			fmt.Fprintf(&sb, "[@%s: %v]\n", p, err)
			continue
		}
		s := string(data)
		note := ""
		if len(s) > atFileBudget {
			// cut on a line boundary so the block stays tidy
			cut := strings.LastIndex(s[:atFileBudget], "\n")
			if cut <= 0 {
				cut = atFileBudget
			}
			note = fmt.Sprintf("\n[… truncated at line %d of %d — use read_file for the rest]",
				strings.Count(s[:cut], "\n")+1, strings.Count(s, "\n")+1)
			s = s[:cut]
		}
		block := fmt.Sprintf("<file path=%q>\n%s%s\n</file>\n", p, s, note)
		sb.WriteString(block)
		total += len(block)
	}
	if sb.Len() == 0 {
		return text
	}
	return text + "\n\n[attached — user referenced these with @]\n" + sb.String()
}
