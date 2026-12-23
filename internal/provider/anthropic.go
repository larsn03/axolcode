package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// anthropic implements the Anthropic-style /v1/messages format.
type anthropic struct {
	baseURL string
	apiKey  string
}

// NewAnthropic builds an Anthropic-style provider. baseURL may include /v1
// or not; /v1/messages is appended accordingly.
func NewAnthropic(baseURL, apiKey string) Provider {
	return &anthropic{baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey}
}

func (a *anthropic) Name() string { return "anthropic" }

const anthropicVersion = "2023-06-01"

func (a *anthropic) endpoint() string {
	switch {
	case strings.HasSuffix(a.baseURL, "/v1/messages"):
		return a.baseURL
	case strings.HasSuffix(a.baseURL, "/v1"):
		return a.baseURL + "/messages"
	default:
		return a.baseURL + "/v1/messages"
	}
}

func (a *anthropic) headers() map[string]string {
	h := map[string]string{"anthropic-version": anthropicVersion}
	if a.apiKey != "" {
		h["x-api-key"] = a.apiKey
	}
	return h
}

// ---------- request shapes ----------

type anBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
	Source    *anSource       `json:"source,omitempty"` // image blocks
}

type anSource struct {
	Type      string `json:"type"` // base64
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anMsg struct {
	Role    string    `json:"role"`
	Content []anBlock `json:"content"`
}

type anTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type anRequest struct {
	Model     string      `json:"model"`
	System    string      `json:"system,omitempty"`
	Messages  []anMsg     `json:"messages"`
	Tools     []anTool    `json:"tools,omitempty"`
	Stream    bool        `json:"stream"`
	MaxTokens int         `json:"max_tokens"`
	Thinking  *anThinking `json:"thinking,omitempty"`
}

type anThinking struct {
	Type         string `json:"type"` // always "enabled"
	BudgetTokens int    `json:"budget_tokens"`
}

// applyThinking maps effort words to Anthropic's extended-thinking budget.
// budget_tokens must stay below max_tokens.
func applyThinking(body *anRequest, opts Options) {
	var budget int
	switch strings.ToLower(strings.TrimSpace(opts.Reasoning)) {
	case "", "none", "off", "false":
		return
	case "minimal", "low":
		budget = 2048
	case "medium":
		budget = 8192
	default: // high
		budget = 16384
	}
	if budget >= body.MaxTokens {
		budget = max(1024, body.MaxTokens-1024)
	}
	body.Thinking = &anThinking{Type: "enabled", BudgetTokens: budget}
}

func toolResultContent(m Msg) []anBlock {
	b := anBlock{Type: "tool_result", ToolUseID: m.CallID, IsError: m.IsError}
	b.Content = mustJSON(m.Text)
	return []anBlock{b}
}

func mustJSON(s string) json.RawMessage {
	v, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return v
}

// build converts the neutral message list into Anthropic messages, merging
// consecutive same-role entries (the API requires alternating roles).
func (a *anthropic) build(msgs []Msg) []anMsg {
	var out []anMsg
	var cur *anMsg
	flush := func() {
		if cur != nil && len(cur.Content) > 0 {
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, m := range msgs {
		switch m.Role {
		case RoleTool:
			if cur == nil || cur.Role != "user" {
				flush()
				cur = &anMsg{Role: "user"}
			}
			cur.Content = append(cur.Content, toolResultContent(m)...)
		case RoleAssistant:
			flush()
			cur = &anMsg{Role: "assistant"}
			if m.Text != "" {
				cur.Content = append(cur.Content, anBlock{Type: "text", Text: m.Text})
			}
			for _, c := range m.Calls {
				input := c.Args
				if strings.TrimSpace(input) == "" {
					input = "{}"
				}
				cur.Content = append(cur.Content, anBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: json.RawMessage(input)})
			}
			if len(cur.Content) == 0 {
				cur.Content = append(cur.Content, anBlock{Type: "text", Text: "…"})
			}
		default: // user (incl. system-ish reminders carried as user text)
			if cur == nil || cur.Role != "user" {
				flush()
				cur = &anMsg{Role: "user"}
			}
			for _, im := range m.Images {
				cur.Content = append(cur.Content, anBlock{Type: "image",
					Source: &anSource{Type: "base64", MediaType: im.MIME, Data: im.Data}})
			}
			if m.Text != "" {
				cur.Content = append(cur.Content, anBlock{Type: "text", Text: m.Text})
			}
		}
	}
	flush()
	// Anthropic requires the first message to be user-role.
	if len(out) > 0 && out[0].Role != "user" {
		out = append([]anMsg{{Role: "user", Content: []anBlock{{Type: "text", Text: "(session continuation)"}}}}, out...)
	}
	return out
}

// ---------- streaming ----------

type anStreamEvent struct {
	Type  string `json:"type"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	Delta *struct {
		Type        string `json:"type"`
		StopReason  string `json:"stop_reason"`
		PartialJSON string `json:"partial_json"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
	} `json:"delta"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Usage *struct {
		InputTokens          int `json:"input_tokens"`
		OutputTokens         int `json:"output_tokens"`
		CacheReadInputTokens int `json:"cache_read_input_tokens"`
	} `json:"usage"`
	Message *struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func (a *anthropic) Stream(ctx context.Context, system string, msgs []Msg, tools []ToolSchema, opts Options) (<-chan Event, error) {
	cctx, cancel := withTimeout(ctx)
	body := anRequest{
		Model:     opts.Model,
		System:    system,
		Messages:  a.build(msgs),
		Stream:    true,
		MaxTokens: orDefault(opts.MaxTokens, 8192),
	}
	applyThinking(&body, opts)
	for _, t := range tools {
		params := t.Params
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		body.Tools = append(body.Tools, anTool{Name: t.Name, Description: t.Description, InputSchema: params})
	}
	resp, err := doStream(cctx, a.endpoint(), a.headers(), body)
	if err != nil {
		cancel()
		return nil, err
	}
	events := make(chan Event, 64)
	go func() {
		defer close(events)
		defer cancel()
		defer resp.Body.Close()

		data := make(chan string)
		go scanSSE(resp.Body, data)

		type accBlock struct {
			id, name string
			args     strings.Builder
			kind     string
		}
		var blocks []accBlock
		var usage Usage
		for payload := range data {
			select {
			case <-cctx.Done():
				return
			default:
			}
			// payload lines carry the JSON event; "data: type" is
			// unnecessary, the JSON body has "type".
			var ev anStreamEvent
			if json.Unmarshal([]byte(payload), &ev) != nil {
				continue
			}
			if ev.Error != nil {
				send(cctx, events, Event{Type: EvtErr, Err: fmt.Errorf("%s: %s", ev.Error.Type, ev.Error.Message)})
				continue
			}
			switch ev.Type {
			case "message_start":
				if ev.Message != nil {
					usage.Prompt = ev.Message.Usage.InputTokens
					usage.Completion = ev.Message.Usage.OutputTokens
				}
			case "content_block_start":
				if ev.ContentBlock != nil {
					blocks = append(blocks, accBlock{id: ev.ContentBlock.ID, name: ev.ContentBlock.Name, kind: ev.ContentBlock.Type})
				}
			case "content_block_delta":
				if ev.Delta == nil {
					continue
				}
				switch ev.Delta.Type {
				case "text_delta":
					send(cctx, events, Event{Type: EvtDelta, Text: ev.Delta.Text})
				case "thinking_delta":
					send(cctx, events, Event{Type: EvtThinking, Text: ev.Delta.Thinking})
				case "input_json_delta":
					if n := len(blocks); n > 0 {
						blocks[n-1].args.WriteString(ev.Delta.PartialJSON)
					}
				}
			case "content_block_stop":
				if n := len(blocks); n > 0 {
					b := blocks[n-1]
					if b.kind == "tool_use" {
						args := b.args.String()
						if strings.TrimSpace(args) == "" {
							args = "{}"
						}
						send(cctx, events, Event{Type: EvtToolCall, Call: ToolCall{ID: b.id, Name: b.name, Args: args}})
					}
					blocks = blocks[:n-1]
				}
			case "message_delta":
				if ev.Usage != nil {
					usage.Completion = ev.Usage.OutputTokens
				}
			case "message_stop":
				send(cctx, events, Event{Type: EvtUsage, Usage: usage})
				send(cctx, events, Event{Type: EvtDone})
			}
		}
	}()
	return events, nil
}

func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// ---------- non-streaming ----------

func (a *anthropic) Complete(ctx context.Context, system, prompt string, opts Options) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	body := anRequest{
		Model:     opts.Model,
		System:    system,
		Messages:  a.build([]Msg{{Role: RoleUser, Text: prompt}}),
		MaxTokens: orDefault(opts.MaxTokens, 4096),
	}
	applyThinking(&body, opts)
	data, err := doJSON(cctx, "POST", a.endpoint(), a.headers(), body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Content []anBlock `json:"content"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, blk := range resp.Content {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return strings.TrimSpace(b.String()), nil
}
