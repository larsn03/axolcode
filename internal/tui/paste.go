package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/provider"
)

// pi-style paste handling: a drop of text or an image never floods the
// input. Pasted blobs collapse into small chips — [pasted #N], [link #N],
// [image #N] — or straight into @-mentions (file paths, file:// URIs).
// Chips expand into real content only in the message that gets sent; the
// transcript keeps the tidy one-liner. Ctrl+V goes to the system
// clipboard itself: screenshot images become real [image #N] attachments.

const pasteChipRuneLen = 20 // a KeyRunes burst this long is a paste, not typing

var (
	rePasteChip = regexp.MustCompile(`\[pasted #(\d+)\]`)
	reLinkChip  = regexp.MustCompile(`\[link #(\d+)\]`)
	reImgChip   = regexp.MustCompile(`\[image #(\d+)\]`)
	reDataImg   = regexp.MustCompile(`(?i)data:image/(png|jpe?g|gif|webp|bmp);base64,([A-Za-z0-9+/=\s]{16,})`)
	reImgSrc    = regexp.MustCompile(`(?i)<img[^>]*\bsrc="([^"]+)"`)
	reFileURI   = regexp.MustCompile(`file://\S+`)
)

// insertPaste turns one paste event into a chip (or @-mention) in the input.
func (a *App) insertPaste(raw string) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return
	}

	// image copied from a browser / office app: terminals paste an HTML
	// <img src="data:image/png;base64,..."> tag. Decode it into a real
	// attachment; the prompt only shows [image #N].
	if m := reDataImg.FindStringSubmatch(text); m != nil {
		b64 := strings.Join(strings.Fields(m[2]), "") // terminals wrap long lines
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			a.setStatus("pasted image: bad base64")
			return
		}
		if n, ok := a.addPastedImage(normalizeImgExt(m[1]), data); ok {
			a.insertChip(fmt.Sprintf("[image #%d]", n))
		}
		return
	}

	// <img src="https://…"> without payload — the URL is the useful part.
	if m := reImgSrc.FindStringSubmatch(text); m != nil && !strings.Contains(m[1], "base64") {
		if target, ok := a.uriOrURL(m[1]); ok {
			a.insertChipMention(target)
			return
		}
	}

	// file managers and KDE apps paste file:// URIs (sometimes wrapped in
	// x-special/… or text/uri-list lines): pick the first local path.
	for _, u := range reFileURI.FindAllString(text, 4) {
		if p := fileURIPath(u); p != "" {
			if fi, err := os.Stat(config.ExpandHome(p)); err == nil && !fi.IsDir() {
				a.insertChipMention(p)
				return
			}
		}
	}

	// a bare path to an existing file becomes an @-mention — the pi trick
	// for dropped documents and images: chip-sized input, full content sent.
	for _, line := range strings.Fields(text) {
		if !strings.HasPrefix(line, "/") && !strings.HasPrefix(line, "~") && !strings.HasPrefix(line, "./") {
			continue
		}
		if fi, err := os.Stat(config.ExpandHome(line)); err == nil && !fi.IsDir() {
			a.insertChipMention(line)
			return
		}
	}

	n := a.nextPasteNum()
	if isURL(text) {
		a.pastes[n] = text
		a.insertChip(fmt.Sprintf("[link #%d]", n))
		return
	}
	a.pastes[n] = raw
	a.insertChip(fmt.Sprintf("[pasted #%d]", n))
}

// insertChip places a label at the cursor and keeps the input tidy.
func (a *App) insertChip(label string) {
	a.takeSel() // a paste replaces whatever was marked
	a.input.InsertString(" " + label + " ")
	a.resizeInput()
}

// insertChipMention routes a known file into the @-mention machinery and a
// remote URL into a link chip.
func (a *App) insertChipMention(target string) {
	if isURL(target) {
		n := a.nextPasteNum()
		a.pastes[n] = target
		a.insertChip(fmt.Sprintf("[link #%d]", n))
		return
	}
	a.takeSel()
	a.input.InsertString(" @" + target + " ")
	a.resizeInput()
}

// addPastedImage stores clipboard image bytes for the next send.
func (a *App) addPastedImage(mime string, data []byte) (int, bool) {
	if len(data) > atMaxImageKB*1024 {
		a.setStatus(fmt.Sprintf("pasted image too big (%d KB, cap %d MB)", len(data)/1024, atMaxImageKB/1024))
		return 0, false
	}
	n := a.nextImgNum() // also prunes payloads whose chips were deleted
	if len(a.pasteImgs) >= atMaxImages {
		a.setStatus(fmt.Sprintf("already %d images pasted into this message", atMaxImages))
		return 0, false
	}
	a.pasteImgs[n] = provider.Image{MIME: mime, Data: base64.StdEncoding.EncodeToString(data)}
	return n, true
}

// chipNums collects chip numbers still referenced in an input string.
func chipNums(val string, res ...*regexp.Regexp) map[int]bool {
	used := map[int]bool{}
	for _, re := range res {
		for _, sm := range re.FindAllStringSubmatch(val, -1) {
			if n, err := strconv.Atoi(sm[1]); err == nil {
				used[n] = true
			}
		}
	}
	return used
}

// nextPasteNum reuses freed slots: delete [pasted #1] from the input and
// the next paste is #1 again — pi does the same, numbers describe the
// current message, not paste history. Orphaned payloads are pruned.
func (a *App) nextPasteNum() int {
	if a.pastes == nil {
		a.pastes = map[int]string{}
	}
	used := chipNums(a.input.Value(), rePasteChip, reLinkChip)
	for k := range a.pastes {
		if !used[k] {
			delete(a.pastes, k)
		}
	}
	return firstFree(used, 512)
}

// nextImgNum is the [image #N] counterpart of nextPasteNum.
func (a *App) nextImgNum() int {
	if a.pasteImgs == nil {
		a.pasteImgs = map[int]provider.Image{}
	}
	used := chipNums(a.input.Value(), reImgChip)
	for k := range a.pasteImgs {
		if !used[k] {
			delete(a.pasteImgs, k)
		}
	}
	return firstFree(used, atMaxImages+1)
}

func firstFree(used map[int]bool, cap int) int {
	for n := 1; n <= cap; n++ {
		if !used[n] {
			return n
		}
	}
	return cap + 1
}

// expandPastes swaps chips for content right before sending; pasted images
// ride along as real multimodal parts.
func (a *App) expandPastes(text string) (string, []provider.Image) {
	var imgs []provider.Image
	if len(a.pastes) == 0 && len(a.pasteImgs) == 0 {
		return text, nil
	}
	expand := func(re *regexp.Regexp, f func(int) string) {
		text = re.ReplaceAllStringFunc(text, func(m string) string {
			sm := re.FindStringSubmatch(m)
			if sm == nil {
				return m
			}
			var n int
			if _, err := fmt.Sscanf(sm[1], "%d", &n); err != nil {
				return m
			}
			return f(n)
		})
	}
	expand(rePasteChip, func(n int) string {
		if v, ok := a.pastes[n]; ok {
			return v
		}
		return missingNote(n)
	})
	expand(reLinkChip, func(n int) string {
		if v, ok := a.pastes[n]; ok {
			return v
		}
		return missingNote(n)
	})
	expand(reImgChip, func(n int) string {
		img, ok := a.pasteImgs[n]
		if !ok {
			return missingNote(n)
		}
		if !a.sess.SupportsImages() {
			return fmt.Sprintf("[pasted image #%d skipped — model is text-only; add `inputs: [text, images]` to its config]", n)
		}
		raw, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			raw = nil
		}
		imgs = append(imgs, img)
		return fmt.Sprintf("[pasted image #%d attached (%s, %d KB) — look at it above]",
			n, img.MIME, len(raw)/1024)
	})
	return text, imgs
}

func missingNote(n int) string { return fmt.Sprintf("[pasted item #%d missing]", n) }

// clipMsg carries the result of a Ctrl+V clipboard grab.
type clipMsg struct {
	mime string
	data []byte
	text string
}

// clipboardCmd grabs the system clipboard: image/png first, text second.
func (a *App) clipboardCmd() tea.Cmd {
	return func() tea.Msg {
		for _, c := range []*exec.Cmd{
			exec.Command("wl-paste", "--type", "image/png"),
			exec.Command("xclip", "-selection", "clipboard", "-o", "-t", "image/png"),
			exec.Command("xsel", "--clipboard", "--output", "--target=image/png"),
		} {
			if !toolExists(c.Path) {
				continue
			}
			out, err := c.Output()
			if err != nil || len(out) < 32 {
				continue
			}
			if mime := sniffImage(out); mime != "" {
				return clipMsg{mime: mime, data: out}
			}
		}
		for _, c := range []*exec.Cmd{
			exec.Command("wl-paste"),
			exec.Command("xclip", "-selection", "clipboard", "-o", "-t", "TEXT"),
			exec.Command("xsel", "--clipboard", "--output"),
		} {
			if !toolExists(c.Path) {
				continue
			}
			var stdout bytes.Buffer
			c.Stdout = &stdout
			if err := c.Run(); err == nil && stdout.Len() > 0 {
				return clipMsg{text: stdout.String()}
			}
		}
		return clipMsg{}
	}
}

func toolExists(path string) bool {
	_, err := exec.LookPath(path)
	return err == nil
}

// sniffImage identifies pasted bytes by magic number.
func sniffImage(b []byte) string {
	switch {
	case len(b) > 12 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(b) > 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "image/jpeg"
	case len(b) > 6 && string(b[:6]) == "GIF87a" || len(b) > 6 && string(b[:6]) == "GIF89a":
		return "image/gif"
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	case len(b) > 2 && b[0] == 'B' && b[1] == 'M':
		return "image/bmp"
	}
	return ""
}

func normalizeImgExt(ext string) string {
	ext = strings.ToLower(ext)
	if ext == "jpg" {
		ext = "jpeg"
	}
	return "image/" + ext
}

// fileURIPath converts file:///home/x/y.png (percent-encoded) to a path.
func fileURIPath(u string) string {
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Host != "" && parsed.Host != "localhost") {
		return ""
	}
	p := parsed.Path
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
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

// uriOrURL maps an <img src=...> value to a local path or a plain URL.
func (a *App) uriOrURL(src string) (string, bool) {
	if strings.HasPrefix(src, "file://") {
		p := fileURIPath(src)
		if _, err := os.Stat(config.ExpandHome(p)); err == nil {
			return p, true
		}
		return "", false
	}
	if isURL(src) {
		return src, true
	}
	return "", false
}
