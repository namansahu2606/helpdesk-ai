package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// ToolFunc runs one tool. args is the JSON object the model sent. The
// returned string (or error text) goes back to the model as the tool result.
type ToolFunc func(ctx context.Context, args json.RawMessage) (string, error)

// ErrTooManySteps means the model kept calling tools without finishing.
var ErrTooManySteps = errors.New("agent: too many steps")

// Agent runs the tool-calling loop: send the conversation and tools, run
// any tools the model asks for, add their results, and repeat until the
// model answers with plain text.
type Agent struct {
	LLM   LLM
	Tools []Tool
	Funcs map[string]ToolFunc
	// MaxSteps caps the number of model calls. It is the safety net
	// against a model that loops forever, not a knob to raise when the
	// prompt is unclear.
	MaxSteps int
}

// Run starts a conversation with the system and user messages and returns
// the model's final text, the whole transcript, and an error if the model
// failed or ran out of steps. Steps used = number of assistant messages in
// the transcript.
func (a *Agent) Run(ctx context.Context, system, user string) (string, []Message, error) {
	return a.Continue(ctx, []Message{{Role: "system", Content: system}, {Role: "user", Content: user}})
}

// Continue runs the loop on an existing transcript, for example after the
// caller appended a follow-up user message. MaxSteps counts every model
// call in the transcript, including earlier ones, so continuing never
// extends the budget.
func (a *Agent) Continue(ctx context.Context, msgs []Message) (string, []Message, error) {
	for Steps(msgs) < a.MaxSteps {
		reply, err := a.LLM.Chat(ctx, msgs, a.Tools)
		if err != nil {
			return "", msgs, err
		}
		reply.Role = "assistant"
		msgs = append(msgs, reply)

		if len(reply.ToolCalls) == 0 {
			return reply.Content, msgs, nil // the model is done
		}
		for _, call := range reply.ToolCalls {
			msgs = append(msgs, Message{Role: "tool", ToolCallID: call.ID, Content: a.runTool(ctx, call)})
		}
	}
	return "", msgs, ErrTooManySteps
}

// runTool runs one call. Unknown tools and tool errors are returned to the
// model as text instead of stopping the run, so the model can correct
// itself (for example, pick a valid category).
func (a *Agent) runTool(ctx context.Context, call ToolCall) string {
	fn, ok := a.Funcs[call.Function.Name]
	if !ok {
		return fmt.Sprintf("error: unknown tool %q", call.Function.Name)
	}
	args := json.RawMessage(call.Function.Arguments)
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	out, err := fn(ctx, args)
	if err != nil {
		return "error: " + err.Error()
	}
	return out
}

// Steps counts the model calls in a transcript.
func Steps(msgs []Message) int {
	n := 0
	for _, m := range msgs {
		if m.Role == "assistant" {
			n++
		}
	}
	return n
}
