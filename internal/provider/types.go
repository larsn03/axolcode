// Package provider abstracts chat-completion backends behind one streaming
// interface. Two wire formats are supported: OpenAI-compatible
// /v1/chat/completions and Anthropic-style /v1/messages.
package provider

import "context"

// Role of a conversation participant.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool" // tool result; CallID refers to the tool call
)

// ToolCall is one tool invocation requested by the model. Args is the raw
// JSON object string produced by the model.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"`
}

// Image is an inline image attachment carried by a user message. Data is
// base64; MIME is e.g. "image/png". Only sent to models whose spec
// declares images in their inputs.
type Image struct {
	MIME string `json:"mime"`
	Data string `json:"data"`
}

// Msg is one conversation entry. Assistant messages may carry Text and/or
// Calls; tool results use Role with CallID set; user messages may carry
// inline images.
type Msg struct {
	Role     Role       `json:"role"`
	Text     string     `json:"text,omitempty"`
	Thinking string     `json:"thinking,omitempty"` // model reasoning trace, not sent back to APIs
	Calls    []ToolCall `json:"calls,omitempty"`
	CallID   string     `json:"call_id,omitempty"`
	IsError  bool       `json:"is_error,omitempty"`
	Images   []Image    `json:"images,omitempty"`
}

// Usage reports token counts for one model exchange.
type Usage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
}

// ToolSchema describes a tool for the model.
type ToolSchema struct {
	Name        string
	Description string
	Params      map[string]any // JSON Schema object
}

// EventType classifies provider stream events.
type EventType int

const (
	EvtDelta    EventType = iota // assistant text delta
	EvtThinking                  // reasoning/thinking trace delta
	EvtToolCall                  // complete tool call (args finalized)
	EvtUsage                     // token usage for the exchange
	EvtDone                      // stream finished normally
	EvtErr                       // transport/API error
)

// Event is one streamed item.
type Event struct {
	Type  EventType
	Text  string
	Call  ToolCall
	Usage Usage
	Err   error
}

// Options selects the model for one request.
type Options struct {
	Model     string
	MaxTokens int
	// Reasoning is the per-model effort: "", "none", "minimal", "low",
	// "medium", "high". Empty means "the model decides".
	Reasoning string
}

// Provider streams one assistant turn.
type Provider interface {
	// Name identifies the backend implementation ("openai"/"anthropic").
	Name() string
	// Stream sends system + msgs + tools and streams the response. The
	// returned channel closes when the exchange ends. Cancelling ctx aborts.
	Stream(ctx context.Context, system string, msgs []Msg, tools []ToolSchema, opts Options) (<-chan Event, error)
	// Complete is a synchronous non-streaming completion (used for
	// compaction summaries and session titles).
	Complete(ctx context.Context, system, prompt string, opts Options) (string, error)
}
