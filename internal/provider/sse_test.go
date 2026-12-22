package provider

import (
	"strings"
	"testing"
)

func TestScanSSE(t *testing.T) {
	in := "data: {\"a\":1}\n\ndata: multi\ndata: line\n\ndata: [DONE]\n\n"
	out := make(chan string, 8)
	go scanSSE(strings.NewReader(in), out)
	var got []string
	for s := range out {
		got = append(got, s)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 events, got %q", got)
	}
	if got[0] != `{"a":1}` {
		t.Errorf("event0 = %q", got[0])
	}
	if got[1] != "multi\nline" {
		t.Errorf("multi-line data not joined: %q", got[1])
	}
	if got[2] != "[DONE]" {
		t.Errorf("[DONE] should still surface to the caller for termination logic: %q", got[2])
	}
}
