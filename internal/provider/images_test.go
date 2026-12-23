package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpenAIImageParts(t *testing.T) {
	o := &openai{}
	msgs := o.buildMessages("sys", []Msg{{Role: RoleUser, Text: "look",
		Images: []Image{{MIME: "image/png", Data: "QUJD"}}}})
	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`"type":"image_url"`, `data:image/png;base64,QUJD`, `"type":"text"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func TestAnthropicImageBlocks(t *testing.T) {
	a := &anthropic{}
	msgs := a.build([]Msg{{Role: RoleUser, Text: "look",
		Images: []Image{{MIME: "image/jpeg", Data: "QUJD"}}}})
	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`"type":"image"`, `"media_type":"image/jpeg"`, `"data":"QUJD"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func TestPlainMessagesStayStrings(t *testing.T) {
	o := &openai{}
	msgs := o.buildMessages("", []Msg{{Role: RoleUser, Text: "hi"}})
	raw, _ := json.Marshal(msgs)
	if !strings.Contains(string(raw), `"content":"hi"`) {
		t.Errorf("text-only content should stay a plain string: %s", raw)
	}
}
