// Package ai is a small client for OpenAI-compatible Chat Completions APIs
// (Ollama, OpenAI, Gemini and others) plus a generic tool-calling agent loop.
// It has no SDK dependency: the request and response are plain JSON.
package ai

import (
	"context"
	"encoding/json"
)

// Message is one chat message. Role is "system", "user", "assistant" or
// "tool".
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// ToolCalls is set on assistant messages that ask for tools to run.
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// ToolCallID links a "tool" message to the call it answers.
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// ToolCall is the model asking for one tool to be run.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"` // always "function"
	Function FunctionCall `json:"function"`
}

// FunctionCall names the tool and carries its arguments.
type FunctionCall struct {
	Name string `json:"name"`
	// Arguments is a JSON object encoded as a string (that is how the
	// OpenAI format sends it). Some servers send a raw object instead;
	// UnmarshalJSON accepts both.
	Arguments string `json:"arguments"`
}

// UnmarshalJSON accepts arguments either as a JSON string (the OpenAI
// format) or as a raw JSON object (sent by some compatible servers).
func (f *FunctionCall) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.Name = raw.Name
	var s string
	if err := json.Unmarshal(raw.Arguments, &s); err == nil {
		f.Arguments = s
		return nil
	}
	f.Arguments = string(raw.Arguments)
	return nil
}

// Tool describes a function the model may call.
type Tool struct {
	Type     string      `json:"type"` // "function"
	Function FunctionDef `json:"function"`
}

// FunctionDef is a tool's name, the description the model reads, and the
// JSON Schema of its arguments.
type FunctionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// LLM is what the agent needs from a model. The HTTP Client and the
// scripted fakes used in tests both implement it.
type LLM interface {
	Chat(ctx context.Context, msgs []Message, tools []Tool) (Message, error)
}
