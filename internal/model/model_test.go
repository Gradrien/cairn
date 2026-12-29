package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T, code int, answer string, got *map[string]any) Model {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if got != nil {
			_ = json.Unmarshal(data, got)
		}
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(s.Close)
	t.Setenv("K", "sk-secret")
	m, err := New(Config{Provider: "openai", Model: "x", BaseURL: s.URL + "/v1", APIKeyEnv: "K"})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestOpenAI(t *testing.T) {
	var got map[string]any
	m := server(t, 200, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}}]}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`, &got)
	r, err := m.Complete(context.Background(), Request{System: "s", MaxOutput: 50, Tools: []ToolDef{{Name: "f", Schema: json.RawMessage(`{}`)}},
		Messages: []Message{{Role: User, Text: "u"}, {Role: Assistant, Calls: []ToolCall{{ID: "0", Name: "f", Args: "{}"}}}, {Role: Tool, CallID: "0", Text: "r"}}})
	if err != nil || r.Stop != StopTools || r.Message.Calls[0].Args != `{"a":1}` || r.Usage != (Usage{12, 3, true}) {
		t.Fatalf("%+v %v", r, err)
	}
	if ms := got["messages"].([]any); len(ms) != 4 || ms[3].(map[string]any)["tool_call_id"] != "0" || got["max_tokens"].(float64) != 50 {
		t.Fatalf("%v", got)
	}
}

func TestOpenAIErrors(t *testing.T) {
	var e *Error
	_, err := server(t, 429, "slow down sk-secret", nil).Complete(context.Background(), Request{})
	if !errors.As(err, &e) || !e.Transient || !e.Free || e.RetryAfter != 7*time.Second || strings.Contains(e.Msg, "sk-secret") {
		t.Fatalf("%+v", err)
	}
	if _, err := server(t, 400, "bad", nil).Complete(context.Background(), Request{}); !errors.As(err, &e) || e.Transient {
		t.Fatalf("%+v", err)
	}
	// Cut by the limit: the call is incomplete, and must not run.
	r, err := server(t, 200, `{"choices":[{"finish_reason":"length","message":{"tool_calls":[{"function":{"name":"f","arguments":"{"}}]}}]}`, nil).Complete(context.Background(), Request{})
	if err != nil || r.Stop != StopLength || len(r.Message.Calls) != 0 || r.Usage.Known {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := New(Config{Provider: "openai", Model: "x", BaseURL: "http://example.org/v1"}); err == nil {
		t.Fatal("plain http to another machine")
	}
}

// The real Claude Code is not called here: only what cairn sends and reads.
func TestClaudeCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\necho \"$@\" > " + bin + ".args\ncat > " + bin + ".in\n" +
		`echo '{"type":"result","is_error":false,"result":"hello","usage":{"input_tokens":1,"cache_read_input_tokens":20,"cache_creation_input_tokens":300,"output_tokens":4}}'`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := claudeCLI{"sonnet", bin}.Complete(context.Background(), Request{System: "sys", Messages: []Message{{Role: User, Text: "private"}}})
	if err != nil || r.Message.Text != "hello" || r.Usage != (Usage{321, 4, true}) {
		t.Fatalf("%+v %v", r, err)
	}
	args, _ := os.ReadFile(bin + ".args")
	in, _ := os.ReadFile(bin + ".in")
	if strings.Contains(string(args), "private") || string(in) != "private" {
		t.Fatalf("the conversation must go through stdin: %s", args)
	}
	var e *Error
	if _, err := (claudeCLI{"x", bin + "-none"}).Complete(context.Background(), Request{}); !errors.As(err, &e) || e.Transient {
		t.Fatalf("%v", err)
	}
}
