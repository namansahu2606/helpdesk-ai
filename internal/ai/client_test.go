package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeServer answers /chat/completions with a fixed status and body and
// records the last request so tests can check what was sent.
func fakeServer(t *testing.T, status int, body string, got *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret-key" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if got != nil {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, got)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestChatParsesToolCall(t *testing.T) {
	// The OpenAI format: arguments is a JSON object encoded as a string.
	const body = `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[
		{"id":"call_1","type":"function","function":{"name":"search_kb","arguments":"{\"query\":\"refund\"}"}}]}}]}`
	var sent map[string]any
	srv := fakeServer(t, http.StatusOK, body, &sent)

	c := NewClient(srv.URL+"/", "secret-key", "test-model")
	tools := []Tool{{Type: "function", Function: FunctionDef{Name: "search_kb", Parameters: json.RawMessage(`{"type":"object"}`)}}}
	msg, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(msg.ToolCalls))
	}
	call := msg.ToolCalls[0]
	if call.ID != "call_1" || call.Function.Name != "search_kb" || call.Function.Arguments != `{"query":"refund"}` {
		t.Errorf("call = %+v", call)
	}
	if sent["model"] != "test-model" || sent["tools"] == nil {
		t.Errorf("request body = %v", sent)
	}
}

func TestChatAcceptsObjectArguments(t *testing.T) {
	// Some compatible servers send arguments as a raw object.
	const body = `{"choices":[{"message":{"role":"assistant","tool_calls":[
		{"id":"c","type":"function","function":{"name":"set_triage","arguments":{"category":"billing"}}}]}}]}`
	srv := fakeServer(t, http.StatusOK, body, nil)
	msg, err := NewClient(srv.URL, "secret-key", "m").Chat(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.ToolCalls[0].Function.Arguments; got != `{"category":"billing"}` {
		t.Errorf("arguments = %s", got)
	}
}

func TestChatOmitsEmptyTools(t *testing.T) {
	var sent map[string]any
	srv := fakeServer(t, http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`, &sent)
	msg, err := NewClient(srv.URL, "secret-key", "m").Chat(context.Background(), []Message{{Role: "user", Content: "x"}}, nil)
	if err != nil || msg.Content != "done" {
		t.Fatalf("msg = %+v, err = %v", msg, err)
	}
	if _, ok := sent["tools"]; ok {
		t.Error("tools should be omitted when empty")
	}
}

func TestChatErrors(t *testing.T) {
	cases := []struct {
		name, body, want string
		status           int
	}{
		{"error status", `{"error":"model not found"}`, "llm status 404: {\"error\":\"model not found\"}", http.StatusNotFound},
		{"no choices", `{"choices":[]}`, "llm returned no choices", http.StatusOK},
		{"bad json", `not json`, "llm decode", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeServer(t, tc.status, tc.body, nil)
			_, err := NewClient(srv.URL, "secret-key", "m").Chat(context.Background(), nil, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestChatErrorBodyIsCapped(t *testing.T) {
	srv := fakeServer(t, http.StatusInternalServerError, strings.Repeat("x", 5000), nil)
	_, err := NewClient(srv.URL, "secret-key", "m").Chat(context.Background(), nil, nil)
	if err == nil || len(err.Error()) > maxErrorBody+50 {
		t.Fatalf("error not capped: %d bytes", len(err.Error()))
	}
}

func TestChatRespectsContext(t *testing.T) {
	srv := fakeServer(t, http.StatusOK, `{"choices":[]}`, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewClient(srv.URL, "secret-key", "m").Chat(ctx, nil, nil); err == nil {
		t.Fatal("expected an error for a cancelled context")
	}
}

func TestPing(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Method != http.MethodGet {
			t.Errorf("ping request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer ok.Close()
	if err := NewClient(ok.URL, "k", "m").Ping(context.Background()); err != nil {
		t.Errorf("ping = %v", err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer bad.Close()
	if err := NewClient(bad.URL, "k", "m").Ping(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("ping 401 = %v", err)
	}
	if err := NewClient("http://127.0.0.1:1", "k", "m").Ping(context.Background()); err == nil {
		t.Error("ping to a closed port succeeded")
	}
}
