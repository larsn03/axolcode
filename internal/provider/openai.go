package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// openai implements the OpenAI-compatible chat-completions format used by
// Ollama, llama.cpp, vLLM, LM Studio and many hosted providers.
type openai struct {
	baseURL string
	apiKey  string
}

// NewOpenAI builds an OpenAI-compatible provider. baseURL may point at the
// server root or an /v1 prefix; the /chat/completions path is appended.
func NewOpenAI(baseURL, apiKey string) Provider {
	return &openai{baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey}
}

func (o *openai) Name() string { return "openai" }

func (o *openai) endpoint() string {
	switch {
	case strings.HasSuffix(o.baseURL, "/chat/completions"):
		return o.baseURL
	case strings.HasSuffix(o.baseURL, "/v1"):
		return o.baseURL + "/chat/completions"
	default:
		return o.baseURL + "/v1/chat/completions"
	}
}

func (o *openai) headers() map[string]string {
	if o.apiKey == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + o.apiKey}
}

// ---------- request shapes ----------

type oaMsg struct {
	Role       string       `json:"role"`
	Content    any          `json:"content"` // string, or []oaPart when images ride along
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

// oaPart is one content part of a multimodal message.
type oaPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *oaImg `json:"image_url,omitempty"`
}

type oaImg struct {
	URL string `json:"url"` // data:<mime>;base64,...
}

type oaToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type oaRequest struct {
	Model              string         `json:"model"`
	Messages           []oaMsg        `json:"messages"`
	Tools              []oaTool       `json:"tools,omitempty"`
	Stream             bool           `json:"stream"`
	StreamOptions      map[string]any `json:"stream_options,omitempty"`
	MaxTokens          int            `json:"max_tokens,omitempty"`
	ReasoningEffort    string         `json:"reasoning_effort,omitempty"`
	ChatTemplateKwargs map[string]any `json:"chat_template_kwargs,omitempty"`
}

// applyReasoning maps the configured effort to request fields. "none" uses
// llama.cpp's chat_template_kwargs (what local runtimes honour); named
// efforts go through the standard reasoning_effort parameter.
func applyReasoning(body *oaRequest, opts Options) {
	switch strings.ToLower(strings.TrimSpace(opts.Reasoning)) {
	case "":
	case "none", "off", "false":
		body.ChatTemplateKwargs = map[string]any{"thinking": false, "reasoning": false}
	default:
		body.ReasoningEffort = strings.ToLower(strings.TrimSpace(opts.Reasoning))
	}
}

// ---------- response shapes ----------

type oaChunk struct {
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Choices []struct {
		Delta struct {
			Content          json.RawMessage `json:"content"`
			ReasoningContent json.RawMessage `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

// deltaText extracts the textual delta; content may be a string, null, or
// (rarely) a content-block array.
func deltaText(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if s[0] == '"' {
		var v string
		if json.Unmarshal(raw, &v) == nil {
			return v
		}
	}
	if s[0] == '[' {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &blocks) == nil {
			var b strings.Builder
			for _, blk := range blocks {
				b.WriteString(blk.Text)
			}
			return b.String()
		}
	}
	return ""
}

// ---------- conversion ----------

func (o *openai) buildMessages(system string, msgs []Msg) []oaMsg {
	out := make([]oaMsg, 0, len(msgs)+1)
	if system != "" {
		out = append(out, oaMsg{Role: "system", Content: system})
	}
	for _, m := range msgs {
		switch m.Role {
		case RoleTool:
			out = append(out, oaMsg{Role: "tool", Content: m.Text, ToolCallID: m.CallID})
		case RoleAssistant:
			var calls []oaToolCall
			for _, c := range m.Calls {
				t := oaToolCall{ID: c.ID, Type: "function"}
				t.Function.Name = c.Name
				t.Function.Arguments = c.Args
				calls = append(calls, t)
			}
			out = append(out, oaMsg{Role: "assistant", Content: m.Text, ToolCalls: calls})
		default:
			if len(m.Images) > 0 {
				parts := make([]oaPart, 0, len(m.Images)+1)
				if m.Text != "" {
					parts = append(parts, oaPart{Type: "text", Text: m.Text})
				}
				for _, im := range m.Images {
					parts = append(parts, oaPart{Type: "image_url",
						ImageURL: &oaImg{URL: "data:" + im.MIME + ";base64," + im.Data}})
				}
				out = append(out, oaMsg{Role: string(m.Role), Content: parts})
			} else {
				out = append(out, oaMsg{Role: string(m.Role), Content: m.Text})
			}
		}
	}
	return out
}

func (o *openai) buildTools(tools []ToolSchema) []oaTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]oaTool, 0, len(tools))
	for _, t := range tools {
		var v oaTool
		v.Type = "function"
		v.Function.Name = t.Name
		v.Function.Description = t.Description
		params := t.Params
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		v.Function.Parameters = params
		out = append(out, v)
	}
	return out
}

// ---------- streaming ----------

func (o *openai) Stream(ctx context.Context, system string, msgs []Msg, tools []ToolSchema, opts Options) (<-chan Event, error) {
	cctx, cancel := withTimeout(ctx)
	body := oaRequest{
		Model:         opts.Model,
		Messages:      o.buildMessages(system, msgs),
		Tools:         o.buildTools(tools),
		Stream:        true,
		StreamOptions: map[string]any{"include_usage": true},
		MaxTokens:     opts.MaxTokens,
	}
	applyReasoning(&body, opts)
	resp, err := doStream(cctx, o.endpoint(), o.headers(), body)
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

		var pending []accCall
		var usage Usage
		failed := false
		for chunk := range data {
			select {
			case <-cctx.Done():
				return
			default:
			}
			if chunk == "[DONE]" {
				break
			}
			var c oaChunk
			if json.Unmarshal([]byte(chunk), &c) != nil {
				continue
			}
			if c.Usage != nil {
				usage.Prompt = c.Usage.PromptTokens
				usage.Completion = c.Usage.CompletionTokens
			}
			for _, ch := range c.Choices {
				if t := deltaText(ch.Delta.Content); t != "" {
					send(cctx, events, Event{Type: EvtDelta, Text: t})
				}
				if t := deltaText(ch.Delta.ReasoningContent); t != "" {
					send(cctx, events, Event{Type: EvtThinking, Text: t})
				}
				for _, tc := range ch.Delta.ToolCalls {
					for len(pending) <= tc.Index {
						pending = append(pending, accCall{})
					}
					if tc.ID != "" {
						pending[tc.Index].id = tc.ID
					}
					if tc.Function.Name != "" {
						pending[tc.Index].name += tc.Function.Name
					}
					pending[tc.Index].args += tc.Function.Arguments
				}
			}
		}
		// scanSSE closed the channel: stream over (EOF or read error).
		select {
		case <-cctx.Done():
			if ctx.Err() != nil {
				// user cancel: caller records the partial itself
				return
			}
			failed = true
		default:
		}
		_ = failed
		for _, p := range pending {
			if p.name == "" {
				continue
			}
			args := p.args
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			send(cctx, events, Event{Type: EvtToolCall, Call: ToolCall{ID: p.id, Name: p.name, Args: args}})
		}
		send(cctx, events, Event{Type: EvtUsage, Usage: usage})
		send(cctx, events, Event{Type: EvtDone})
	}()
	return events, nil
}

type accCall struct {
	id, name, args string
}

func send(ctx context.Context, ch chan Event, e Event) {
	select {
	case ch <- e:
	case <-ctx.Done():
	}
}

// ---------- non-streaming ----------

func (o *openai) Complete(ctx context.Context, system, prompt string, opts Options) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	body := oaRequest{
		Model:     opts.Model,
		Messages:  o.buildMessages(system, []Msg{{Role: RoleUser, Text: prompt}}),
		MaxTokens: opts.MaxTokens,
	}
	applyReasoning(&body, opts)
	data, err := doJSON(cctx, "POST", o.endpoint(), o.headers(), body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("empty completion")
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), nil
}
