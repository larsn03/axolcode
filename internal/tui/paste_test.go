package tui

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/larsn03/axolcode/internal/provider"
)

func TestSniffImage(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	if sniffImage(png) != "image/png" || sniffImage([]byte("hello world")) != "" {
		t.Fatal("sniff broken")
	}
	jpg := append([]byte{0xff, 0xd8, 0xff}, make([]byte, 64)...)
	if sniffImage(jpg) != "image/jpeg" {
		t.Fatal("jpeg sniff")
	}
}

func TestFileURIPath(t *testing.T) {
	if got := fileURIPath("file:///home/user/Pictures/shot.png"); got != "/home/user/Pictures/shot.png" {
		t.Fatalf("got %q", got)
	}
	if got := fileURIPath("file:///home/a%20b/x.png"); got != "/home/a b/x.png" {
		t.Fatalf("space: %q", got)
	}
	if got := fileURIPath("file://host/share/x.png"); got != "" {
		t.Fatalf("remote host should not resolve: %q", got)
	}
}

func TestPasteChipExpand(t *testing.T) {
	a := &App{iAnchor: -1, pastes: map[int]string{1: "https://example.com/x", 2: "long text here"}}
	out, imgs := a.expandPastes("look [link #1] and [pasted #2] ok")
	if out != "look https://example.com/x and long text here ok" || len(imgs) != 0 {
		t.Fatalf("got %q", out)
	}
	// unknown chip numbers survive as a note, not a panic
	out, _ = a.expandPastes("[pasted #9]")
	if !strings.Contains(out, "missing") {
		t.Fatalf("missing note: %q", out)
	}
}

func TestDataURIPasteRegex(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 40)))
	tag := `<img src="data:image/png;base64,` + b64 + `">`
	m := reDataImg.FindStringSubmatch(tag)
	if m == nil || normalizeImgExt(m[1]) != "image/png" {
		t.Fatalf("data uri not matched: %v", m)
	}
	if _, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(m[2]), "")); err != nil {
		t.Fatal(err)
	}
	if m := reImgSrc.FindStringSubmatch(`<img width="10" src="https://cdn.example/a.png">`); m == nil || m[1] != "https://cdn.example/a.png" {
		t.Fatal("img src url")
	}
}

func TestChipReuse(t *testing.T) {
	a := &App{iAnchor: -1, input: textarea.New(), pastes: map[int]string{}, pasteImgs: map[int]provider.Image{}}
	if a.nextImgNum() != 1 {
		t.Fatal("empty input should yield #1")
	}
	a.input.SetValue("look [image #2] and [image #3]")
	if a.nextImgNum() != 1 {
		t.Fatal("free 1 should be reused")
	}
	a.input.SetValue("[image #1] x")
	if n := a.nextImgNum(); n != 2 {
		t.Fatalf("got %d", n)
	}
	a.input.SetValue("")
	if a.nextImgNum() != 1 || len(a.pasteImgs) != 0 {
		t.Fatalf("prune failed: %v", a.pasteImgs)
	}
	a.input.SetValue("[pasted #1] [link #2]")
	a.pastes = map[int]string{1: "a", 2: "b", 7: "gone"}
	if a.nextPasteNum() != 3 {
		t.Fatal("paste numbering")
	}
	if _, ok := a.pastes[7]; ok {
		t.Fatal("orphan not pruned")
	}
}
