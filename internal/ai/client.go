package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxErrorBody caps how much of an error response is kept, so a huge or
// hostile error page can never flood the logs.
const maxErrorBody = 512

// Client talks to any OpenAI-compatible /chat/completions endpoint. Only the
// base URL, API key and model change between providers.
type Client struct {
	BaseURL, APIKey, Model string
	HTTP                   *http.Client
}

// NewClient returns a Client with a 120-second HTTP timeout. Local models on
// a CPU can take a while per call; the caller's context still sets the
// overall budget.
func NewClient(baseURL, apiKey, model string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		HTTP:    &http.Client{Timeout: 120 * time.Second},
	}
}

// chatRequest is the request body. Tools is omitted when there are none,
// because some servers reject an empty list.
type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Tools       []Tool    `json:"tools,omitempty"`
	Temperature float64   `json:"temperature"`
}

// Chat sends the conversation and returns the model's reply, which holds
// either tool calls or final text.
func (c *Client) Chat(ctx context.Context, msgs []Message, tools []Tool) (Message, error) {
	body, err := json.Marshal(chatRequest{
		Model:    c.Model,
		Messages: msgs,
		Tools:    tools,
		// Low temperature: triage should be consistent, not creative.
		Temperature: 0.2,
	})
	if err != nil {
		return Message{}, fmt.Errorf("llm encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Message{}, fmt.Errorf("llm request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// The key is sent but never logged; Ollama ignores it.
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("llm request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return Message{}, fmt.Errorf("llm status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}

	var out struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Message{}, fmt.Errorf("llm decode: %w", err)
	}
	if len(out.Choices) == 0 {
		return Message{}, errors.New("llm returned no choices")
	}
	return out.Choices[0].Message, nil
}

// Ping checks that the LLM server answers, by listing its models. It is
// used by the readiness probe for information only.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("llm status %d", resp.StatusCode)
	}
	return nil
}
