package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/larsn03/axolcode/internal/hooks"
	"github.com/larsn03/axolcode/internal/provider"
	"github.com/larsn03/axolcode/internal/tool"
)

// ErrInterrupted is returned when the user hits ESC.
var ErrInterrupted = errors.New("interrupted")

// Run appends the user message (optionally with inline images) and drives
// the agent loop to completion.
func (s *Session) Run(ctx context.Context, userText string, imgs []provider.Image, onEvent func(Event)) error {
	if userText != "" || len(imgs) > 0 {
		s.appendMsg(provider.Msg{Role: provider.RoleUser, Text: userText, Images: imgs})
		s.setTitle(userText)
	}
	return s.loop(ctx, onEvent)
}

// Continue runs the loop with whatever is already in the transcript (used
// after /skill injection).
func (s *Session) Continue(ctx context.Context, onEvent func(Event)) error {
	return s.loop(ctx, onEvent)
}

func (s *Session) loop(parent context.Context, onEvent func(Event)) error {
	// make the turn cancellable: ESC → Session.Cancel closes the HTTP
	// stream at once rather than after the model finished talking.
	ctx, cancel := context.WithCancel(parent)
	s.cancelMu.Lock()
	s.cancel = cancel
	s.cancelMu.Unlock()
	defer func() {
		cancel()
		s.cancelMu.Lock()
		s.cancel = nil
		s.cancelMu.Unlock()
	}()

	maxTurns := s.Cfg.Agent.MaxTurnsPerTask
	if maxTurns <= 0 {
		maxTurns = 50
	}
	for turn := 0; turn < maxTurns; turn++ {
		if ctx.Err() != nil {
			return ErrInterrupted
		}
		if s.needsCompact() {
			onEvent(Event{Kind: EvInfo, Text: "context window filling — compacting…"})
			if err := s.Compact(ctx, "", onEvent); err != nil {
				onEvent(Event{Kind: EvInfo, Text: "auto-compaction failed: " + err.Error()})
			}
		}
		system := s.system()

		s.mu.Lock()
		prov := s.prov
		opts := s.requestOptions(s.modelSpec)
		opts.Model = s.model
		msgs := s.msgs
		schemas := s.Reg.Schemas()
		s.mu.Unlock()

		var (
			text     strings.Builder
			thinking strings.Builder
			calls    []provider.ToolCall
			usage    provider.Usage
		)
		ch, err := prov.Stream(ctx, system, msgs, schemas, opts)
		if err != nil {
			onEvent(Event{Kind: EvError, Text: s.friendlyErr(err)})
			return err
		}
		var streamErr error
		for ev := range ch {
			switch ev.Type {
			case provider.EvtDelta:
				text.WriteString(ev.Text)
				onEvent(Event{Kind: EvDelta, Text: ev.Text})
			case provider.EvtThinking:
				thinking.WriteString(ev.Text)
				onEvent(Event{Kind: EvThinking, Text: ev.Text})
			case provider.EvtToolCall:
				calls = append(calls, ev.Call)
			case provider.EvtUsage:
				usage = ev.Usage
			case provider.EvtErr:
				streamErr = ev.Err
				onEvent(Event{Kind: EvError, Text: s.friendlyErr(ev.Err)})
			}
		}
		if ctx.Err() != nil {
			return ErrInterrupted
		}
		if streamErr != nil {
			return streamErr
		}

		assistant := provider.Msg{Role: provider.RoleAssistant, Text: text.String(), Thinking: thinking.String(), Calls: calls}
		if assistant.Text != "" || len(assistant.Calls) > 0 || assistant.Thinking != "" {
			s.appendMsg(assistant)
		}
		if usage.Prompt > 0 || usage.Completion > 0 {
			s.mu.Lock()
			s.ctxUsed = usage.Prompt + usage.Completion
			s.mu.Unlock()
			onEvent(Event{Kind: EvUsage, Text: fmt.Sprintf("%d+%d tokens", usage.Prompt, usage.Completion)})
		} else {
			s.updateEstimate()
		}
		if assistant.Text != "" || assistant.Thinking != "" {
			onEvent(Event{Kind: EvAssistantEnd, Text: assistant.Text, Thinking: assistant.Thinking})
		}

		if len(assistant.Calls) == 0 {
			s.updateEstimate()
			return nil
		}
		for _, call := range assistant.Calls {
			if ctx.Err() != nil {
				s.appendMsg(provider.Msg{Role: provider.RoleTool, CallID: call.ID, Text: "Interrupted before execution.", IsError: true})
				continue
			}
			s.execTool(ctx, call, onEvent)
		}
		s.updateEstimate()
	}
	onEvent(Event{Kind: EvInfo, Text: fmt.Sprintf("stopped after %d turns — tell me to continue", maxTurns)})
	return nil
}

func (s *Session) updateEstimate() {
	s.mu.Lock()
	if s.ctxUsed == 0 {
		s.ctxUsed = s.estimateLocked()
	} else {
		// blend: keep provider-reported magnitude but reflect growth
		est := s.estimateLocked()
		if est > s.ctxUsed {
			s.ctxUsed = est
		}
	}
	s.mu.Unlock()
}

// friendlyErr maps common transport failures to actionable text.
func (s *Session) friendlyErr(err error) string {
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "connection refused"), strings.Contains(lower, "no such host"):
		return fmt.Sprintf("%s — is the server running? (checked %s)", msg, s.provName)
	case strings.Contains(lower, "context deadline"), strings.Contains(lower, "timeout"):
		return "the model did not respond in time — a large model may need longer to load; retry"
	case strings.Contains(lower, "401"), strings.Contains(lower, "403"):
		return "auth rejected by the provider — check api_key / api_key_env in config.yaml"
	case strings.Contains(lower, "404"):
		return "endpoint not found — check the provider base_url and model id"
	default:
		return msg
	}
}

// execTool resolves, gates and runs one tool call.
func (s *Session) execTool(ctx context.Context, call provider.ToolCall, onEvent func(Event)) {
	req := &tool.Request{ID: call.ID, Name: call.Name}
	if err := json.Unmarshal([]byte(call.Args), &req.Input); err != nil || req.Input == nil {
		req.Input = map[string]any{}
		if err != nil {
			s.finishTool(call, tool.ErrResult("invalid JSON in tool arguments: %v (%s)", err, call.Name), onEvent)
			return
		}
	}

	t, ok := s.Reg.Get(call.Name)
	if !ok {
		s.finishTool(call, tool.ErrResult("unknown tool %q — available: %s", call.Name, strings.Join(s.Reg.Names(), ", ")), onEvent)
		return
	}

	// permission gate with the live mode
	cfgc := *s.Cfg
	s.mu.Lock()
	cfgc.Permissions.Mode = s.mode
	s.mu.Unlock()

	dec := tool.Check(&cfgc, t, req)
	if dec.Ask {
		if s.Ask == nil {
			dec.Allow, dec.Reason = false, "no UI available to approve"
		} else {
			pr := PermissionRequest{
				Tool: call.Name, Preview: t.Preview(req), Path: t.FilePath(req),
				Reason: dec.Reason, SuggestRule: dec.SuggestRule, Host: s.Be.Host(),
			}
			onEvent(Event{Kind: EvPermission, Req: &pr, Name: call.Name})
			reply := s.Ask(pr)
			dec.Allow = reply.Allow
			if reply.Rule != "" {
				s.Cfg.AddAllowRule(reply.Rule)
			}
		}
	}
	if !dec.Allow {
		s.finishTool(call, tool.ErrResult("permission denied by user%s", suffixReason(dec.Reason)), onEvent)
		return
	}

	// pre hook
	if s.Hooks.Enabled() {
		out := s.Hooks.Run(ctx, hooks.PreToolUse, call.Name, req.Input)
		if out.Blocked {
			s.finishTool(call, tool.ErrResult("blocked by pre_tool_use hook: %s", out.Reason), onEvent)
			return
		}
	}

	onEvent(Event{Kind: EvToolStart, Name: call.Name, Preview: t.Preview(req)})

	res := s.safeExecute(ctx, t, req)

	// post hook
	if s.Hooks.Enabled() {
		out := s.Hooks.Run(ctx, hooks.PostToolUse, call.Name, req.Input)
		if out.Extra != "" {
			res.Data += out.Extra
		}
	}

	res.Data = tool.Cap(res.Data, s.Cfg.Agent.OutputCharLimit)
	s.finishTool(call, res, onEvent)
}

func suffixReason(r string) string {
	if r == "" {
		return ""
	}
	return " (" + r + ")"
}

// safeExecute runs the tool with panic protection and a global cap.
func (s *Session) safeExecute(ctx context.Context, t tool.Tool, req *tool.Request) (res tool.Result) {
	ectx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			res = tool.ErrResult("tool %s panicked: %v", t.Name(), r)
		}
	}()
	return t.Execute(ectx, req)
}

func (s *Session) finishTool(call provider.ToolCall, res tool.Result, onEvent func(Event)) {
	s.appendMsg(provider.Msg{Role: provider.RoleTool, CallID: call.ID, Text: res.Data, IsError: res.IsError})
	onEvent(Event{Kind: EvToolEnd, Name: call.Name, Result: &res, Call: &call})
}
