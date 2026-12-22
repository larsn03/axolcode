package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/larsn03/axolcode/internal/provider"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	os.MkdirAll(dir, 0o755)
	id := NewID()

	st, err := OpenStore(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Message(provider.Msg{Role: provider.RoleUser, Text: "hello axol"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Message(provider.Msg{Role: provider.RoleAssistant, Text: "hi!",
		Calls: []provider.ToolCall{{ID: "c1", Name: "bash", Args: `{"command":"ls"}`}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	recs, err := LoadTranscript(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	var user, asst int
	for _, r := range recs {
		if r.Msg.Role == provider.RoleUser {
			user++
		}
		if r.Msg.Role == provider.RoleAssistant && len(r.Msg.Calls) == 1 {
			asst++
		}
	}
	if user != 1 || asst != 1 {
		t.Fatalf("round-trip lost messages: user=%d asst=%d recs=%d", user, asst, len(recs))
	}

	items, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != id {
		t.Fatalf("List returned %+v", items)
	}
	if err := Delete(dir, id); err != nil {
		t.Fatal(err)
	}
	items, _ = List(dir)
	if len(items) != 0 {
		t.Fatal("delete failed")
	}
}
