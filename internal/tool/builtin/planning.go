package builtin

import (
	"context"
	"fmt"
	"strings"

	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// Todo maintains the model's visible plan for multi-step work.
type Todo struct{ state tool.SessionState }

func NewTodo(s tool.SessionState) *Todo { return &Todo{state: s} }

func (t *Todo) Name() string { return "todo" }

func (t *Todo) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "todo",
		Description: "Replace the session todo list. Use for any task needing 3+ steps: mark exactly one item in_progress at a time, flip to complete as you finish. Returns the rendered list.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"todos": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"content": map[string]any{"type": "string", "description": "Imperative task"},
							"status":  map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "complete", "cancelled"}},
						},
						"required": []string{"content", "status"},
					},
				},
			},
			"required": []string{"todos"},
		},
	}
}

func (t *Todo) Preview(req *tool.Request) string {
	return fmt.Sprintf("set %d todo item(s)", len(tool.GetMaps(req.Input, "todos")))
}
func (t *Todo) Mutating() bool                { return false } // session scratchpad, no side effects
func (t *Todo) FilePath(*tool.Request) string { return "" }

func (t *Todo) Execute(ctx context.Context, req *tool.Request) tool.Result {
	items := tool.GetMaps(req.Input, "todos")
	if len(items) > 30 {
		return tool.ErrResult("too many todos (%d); keep the list under 30", len(items))
	}
	var todos []tool.Todo
	for _, m := range items {
		content, _ := m["content"].(string)
		status, _ := m["status"].(string)
		if content == "" {
			return tool.ErrResult("todo item missing content")
		}
		switch status {
		case "pending", "in_progress", "complete", "cancelled":
		case "":
			status = "pending"
		default:
			return tool.ErrResult("invalid status %q", status)
		}
		todos = append(todos, tool.Todo{Content: content, Status: status})
	}
	return tool.Result{Data: t.state.SetTodos(todos)}
}

// RenderTodos formats the list for display/model.
func RenderTodos(todos []tool.Todo) string {
	if len(todos) == 0 {
		return "(todo list is empty)"
	}
	sym := map[string]string{"pending": "[ ]", "in_progress": "[>]", "complete": "[x]", "cancelled": "[-]"}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Todo list (%d items:\n", len(todos))
	for i, it := range todos {
		s, ok := sym[it.Status]
		if !ok {
			s = "[?]"
		}
		fmt.Fprintf(&sb, "%2d. %s %s\n", i+1, s, it.Content)
	}
	var done, doing int
	for _, it := range todos {
		switch it.Status {
		case "complete", "cancelled":
			done++
		case "in_progress":
			doing++
		}
	}
	fmt.Fprintf(&sb, ") — %d done, %d in progress", done, doing)
	return sb.String()
}

// AskUser pauses the model and asks the human a question in the TUI.
type AskUser struct{ state tool.SessionState }

func NewAskUser(s tool.SessionState) *AskUser { return &AskUser{state: s} }

func (t *AskUser) Name() string { return "ask_user" }

func (t *AskUser) Def() provider.ToolSchema {
	return provider.ToolSchema{
		Name:        "ask_user",
		Description: "Ask the user a question and wait for their answer. Use when a decision genuinely needs the user (ambiguous requirements, destructive choices). Offer concrete options when possible.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question": map[string]any{"type": "string"},
				"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional quick-pick options"},
			},
			"required": []string{"question"},
		},
	}
}

func (t *AskUser) Preview(req *tool.Request) string {
	return tool.FirstLine(tool.GetString(req.Input, "question"), 100)
}
func (t *AskUser) Mutating() bool                { return false }
func (t *AskUser) FilePath(*tool.Request) string { return "" }

func (t *AskUser) Execute(ctx context.Context, req *tool.Request) tool.Result {
	q := tool.GetString(req.Input, "question")
	if q == "" {
		return tool.ErrResult("question is required")
	}
	opts := tool.GetStringSlice(req.Input, "options")
	answer := t.state.AskUser(ctx, q, opts)
	if answer == "" {
		return tool.Result{Data: "(user dismissed the question without answering)"}
	}
	return tool.Result{Data: "User answer: " + answer}
}
