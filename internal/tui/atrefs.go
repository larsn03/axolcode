package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
)

// @-mentions: "@some/path" typed anywhere at a word boundary pulls the
// file (or directory listing) into the message the model actually sees.
// Text files and extracted documents ride along as bounded excerpts;
// images are sent as real attachments when the model declares vision
// (inputs: [text, images]). The transcript keeps the raw mention.

// dots are allowed inside a mention (@note.txt); trailing sentence
// punctuation is trimmed in resolveMention so "@x.txt!" still resolves.
var reAtMention = regexp.MustCompile(`(?:^|\s)@([^\s,;:!?"')\]}<]{1,300})`)

// trimMention strips sentence punctuation that clung to a mention.
func trimMention(s string) string {
	return strings.TrimRight(s, `.,;:!?'")`)
}

const (
	atFileBudget  = 16000 // chars of text per attached document
	atTotalBudget = 60000 // chars across all text mentions in one message
	atDirEntries  = 80
	atMaxImages   = 4
	atMaxImageKB  = 5120
)

var atImageMIME = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp",
}

func (a *App) expandAt(text string) (string, []provider.Image) {
	seen := map[string]bool{}
	var paths []string
	for _, m := range reAtMention.FindAllStringSubmatch(text, -1) {
		p := trimMention(m[1])
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return text, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var sb strings.Builder
	var imgs []provider.Image
	total := 0
	for _, p := range paths {
		abs := a.atAbs(p)
		ext := strings.ToLower(filepath.Ext(p))

		if mime, isImg := atImageMIME[ext]; isImg {
			data, err := a.sess.Be.ReadFile(ctx, abs)
			if err != nil {
				fmt.Fprintf(&sb, "[@%s not found]\n", p)
				continue
			}
			if !a.sess.SupportsImages() {
				fmt.Fprintf(&sb, "[image @%s not attached — current model is text-only; add `inputs: [text, images]` to its config to enable vision]\n", p)
				continue
			}
			if len(data) > atMaxImageKB*1024 {
				fmt.Fprintf(&sb, "[image @%s skipped — %d KB over the %d MB attachment cap]\n", p, len(data)/1024, atMaxImageKB/1024)
				continue
			}
			if len(imgs) >= atMaxImages {
				fmt.Fprintf(&sb, "[image @%s skipped — max %d images per message]\n", p, atMaxImages)
				continue
			}
			imgs = append(imgs, provider.Image{MIME: mime, Data: base64.StdEncoding.EncodeToString(data)})
			fmt.Fprintf(&sb, "[image @%s attached (%s, %d KB) — look at it above]\n", p, mime, len(data)/1024)
			continue
		}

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

		var s string
		switch ext {
		case ".pdf":
			s = a.extractPDF(ctx, abs)
		case ".docx":
			s = a.extractDOCX(ctx, abs)
		default:
			data, err := a.sess.Be.ReadFile(ctx, abs)
			if err != nil {
				fmt.Fprintf(&sb, "[@%s: %v]\n", p, err)
				continue
			}
			s = string(data)
		}
		if strings.HasPrefix(s, "[@") { // extractor complaint
			sb.WriteString(s + "\n")
			continue
		}
		if total >= atTotalBudget {
			fmt.Fprintf(&sb, "[@%s omitted — attachment budget reached]\n", p)
			continue
		}
		note := ""
		if len(s) > atFileBudget {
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
		return text, imgs
	}
	return text + "\n\n[attached — user referenced these with @]\n" + sb.String(), imgs
}

// atAbs resolves an @-path: project-relative, absolute (/x), or home (~)
// all work.
func (a *App) atAbs(p string) string {
	p = config.ExpandHome(p)
	return a.sess.Be.Abs(p)
}

// extractPDF pulls text out of a PDF with pdftotext when available.
func (a *App) extractPDF(ctx context.Context, abs string) string {
	out, err := a.sess.Be.Run(ctx, "", fmt.Sprintf("pdftotext -enc UTF-8 %q - 2>/dev/null", abs), 15*time.Second)
	if err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Combined) == "" {
		return fmt.Sprintf("[@%s: PDF text extraction needs pdftotext (poppler-utils) on the %s host]", abs, a.sess.Be.Host())
	}
	return strings.TrimSpace(out.Combined)
}

// extractDOCX strips the XML of a .docx down to its text.
func (a *App) extractDOCX(ctx context.Context, abs string) string {
	script := fmt.Sprintf(`unzip -p %q word/document.xml 2>/dev/null | sed -e 's/<w:p[ >]/\n/g' -e 's/<[^>]*>//g'`, abs)
	out, err := a.sess.Be.Run(ctx, "", script, 15*time.Second)
	if err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Combined) == "" {
		return fmt.Sprintf("[@%s: .docx extraction needs unzip on the %s host]", abs, a.sess.Be.Host())
	}
	return strings.TrimSpace(out.Combined)
}
