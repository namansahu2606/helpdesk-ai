package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// scriptedLLM returns its replies in order and records every conversation
// it was sent, so tests can check the tool results the agent fed back.
type scriptedLLM struct {
	replies []Message
	err     error
	seen    [][]Message
}

func (s *scriptedLLM) Chat(_ context.Context, msgs []Message, _ []Tool) (Message, error) {
	s.seen = append(s.seen, append([]Message(nil), msgs...))
	if s.err != nil {
		return Message{}, s.err
	}
	if len(s.replies) == 0 {
		return Message{Content: "out of script"}, nil
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}

func call(id, name, args string) Message {
	return Message{ToolCalls: []ToolCall{{ID: id, Type: "function", Function: FunctionCall{Name: name, Arguments: args}}}}
}

func TestAgentRunsToolsUntilFinalAnswer(t *testing.T) {
	llm := &scriptedLLM{replies: []Message{
		call("1", "echo", `{"text":"hello"}`),
		{Content: "all done"},
	}}
	var gotArgs string
	a := &Agent{LLM: llm, MaxSteps: 5, Funcs: map[string]ToolFunc{
		"echo": func(_ context.Context, args json.RawMessage) (string, error) {
			gotArgs = string(args)
			return "echoed", nil
		},
	}}

	final, msgs, err := a.Run(context.Background(), "sys", "user")
	if err != nil {
		t.Fatal(err)
	}
	if final != "all done" || gotArgs != `{"text":"hello"}` {
		t.Errorf("final = %q, args = %q", final, gotArgs)
	}
	// system, user, assistant(call), tool, assistant(final)
	if len(msgs) != 5 || msgs[3].Role != "tool" || msgs[3].ToolCallID != "1" || msgs[3].Content != "echoed" {
		t.Errorf("transcript = %+v", msgs)
	}
	if Steps(msgs) != 2 {
		t.Errorf("steps = %d, want 2", Steps(msgs))
	}
}

func TestAgentReturnsToolErrorsToModel(t *testing.T) {
	llm := &scriptedLLM{replies: []Message{
		call("1", "fail", `{}`),
		call("2", "missing", ``),
		{Content: "ok"},
	}}
	a := &Agent{LLM: llm, MaxSteps: 5, Funcs: map[string]ToolFunc{
		"fail": func(context.Context, json.RawMessage) (string, error) { return "", errors.New("bad input") },
	}}
	if _, _, err := a.Run(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	last := llm.seen[2]
	if got := last[3].Content; got != "error: bad input" {
		t.Errorf("tool error result = %q", got)
	}
	if got := last[5].Content; !strings.Contains(got, `unknown tool "missing"`) {
		t.Errorf("unknown tool result = %q", got)
	}
}

func TestAgentStopsAfterMaxSteps(t *testing.T) {
	loop := make([]Message, 10)
	for i := range loop {
		loop[i] = call("x", "noop", `{}`)
	}
	llm := &scriptedLLM{replies: loop}
	a := &Agent{LLM: llm, MaxSteps: 3, Funcs: map[string]ToolFunc{
		"noop": func(context.Context, json.RawMessage) (string, error) { return "ok", nil },
	}}
	_, msgs, err := a.Run(context.Background(), "s", "u")
	if !errors.Is(err, ErrTooManySteps) {
		t.Fatalf("err = %v, want ErrTooManySteps", err)
	}
	if len(llm.seen) != 3 || Steps(msgs) != 3 {
		t.Errorf("model called %d times, steps %d; want 3", len(llm.seen), Steps(msgs))
	}
}

func TestAgentReturnsLLMError(t *testing.T) {
	boom := errors.New("connection refused")
	a := &Agent{LLM: &scriptedLLM{err: boom}, MaxSteps: 3}
	if _, _, err := a.Run(context.Background(), "s", "u"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestContinueSharesTheStepBudget(t *testing.T) {
	llm := &scriptedLLM{replies: []Message{call("1", "noop", `{}`), {Content: "stopped early"}, call("2", "noop", `{}`)}}
	a := &Agent{LLM: llm, MaxSteps: 3, Funcs: map[string]ToolFunc{
		"noop": func(context.Context, json.RawMessage) (string, error) { return "ok", nil },
	}}
	final, msgs, err := a.Run(context.Background(), "s", "u")
	if err != nil || final != "stopped early" {
		t.Fatalf("final = %q, err = %v", final, err)
	}
	msgs = append(msgs, Message{Role: "user", Content: "keep going"})
	// Two model calls are already used, so only one more is allowed.
	_, msgs, err = a.Continue(context.Background(), msgs)
	if !errors.Is(err, ErrTooManySteps) || Steps(msgs) != 3 {
		t.Fatalf("err = %v, steps = %d; want ErrTooManySteps after 3", err, Steps(msgs))
	}
}
