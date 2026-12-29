package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// openAI speaks the Chat Completions API, the one most local and remote
// servers share.
type openAI struct {
	url, model, key, maxField string
	http                      *http.Client
}

const maxResponse = 16 << 20

func newOpenAI(c Config) (*openAI, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("base_url %q is not an http(s) URL", c.BaseURL)
	}
	if u.Scheme == "http" && !Loopback(u.Hostname()) {
		return nil, fmt.Errorf("base_url %q: plain http is only for this machine", c.BaseURL)
	}
	m := &openAI{url: strings.TrimRight(c.BaseURL, "/") + "/chat/completions", model: c.Model, maxField: c.MaxTokensField,
		// No timeout here: the job's own deadline is in the context.
		http: &http.Client{}}
	if m.maxField == "" {
		m.maxField = "max_tokens"
	}
	if c.APIKeyEnv != "" {
		if m.key = os.Getenv(c.APIKeyEnv); m.key == "" {
			return nil, fmt.Errorf("$%s is empty", c.APIKeyEnv)
		}
	}
	return m, nil
}

// Loopback reports whether host is this machine.
func Loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func (m *openAI) Caps() Caps { return Caps{Tools: true, OutputLimit: true} }

type oaCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaMessage struct {
	Role       string   `json:"role"`
	Content    *string  `json:"content"`
	ToolCalls  []oaCall `json:"tool_calls,omitempty"`
	ToolCallID string   `json:"tool_call_id,omitempty"`
}

func (m *openAI) Complete(ctx context.Context, r Request) (Response, error) {
	msgs := []oaMessage{{Role: "system", Content: &r.System}}
	for _, x := range r.Messages {
		text := x.Text
		o := oaMessage{Role: x.Role, Content: &text, ToolCallID: x.CallID}
		for _, c := range x.Calls {
			oc := oaCall{ID: c.ID, Type: "function"}
			oc.Function.Name, oc.Function.Arguments = c.Name, c.Args
			o.ToolCalls = append(o.ToolCalls, oc)
		}
		msgs = append(msgs, o)
	}
	body := map[string]any{"model": m.model, "messages": msgs, m.maxField: r.MaxOutput}
	if len(r.Tools) > 0 {
		var tools []any
		for _, t := range r.Tools {
			tools = append(tools, map[string]any{"type": "function",
				"function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema}})
		}
		body["tools"] = tools
	}
	data, err := json.Marshal(body)
	if err != nil {
		return Response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, bytes.NewReader(data))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.key != "" {
		req.Header.Set("Authorization", "Bearer "+m.key)
	}
	resp, err := m.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		var op *net.OpError
		return Response{}, &Error{Msg: m.clean("model unreachable: " + err.Error()), Transient: true,
			Free: errors.As(err, &op) && op.Op == "dial"}
	}
	defer resp.Body.Close()
	data, err = io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		return Response{}, &Error{Msg: "model answer cut: " + err.Error(), Transient: true}
	}
	if resp.StatusCode != http.StatusOK {
		s := resp.StatusCode
		return Response{}, &Error{
			Msg:        m.clean(fmt.Sprintf("model answered %d: %s", s, data)),
			Transient:  s == http.StatusRequestTimeout || s == http.StatusTooManyRequests || s >= 500,
			RetryAfter: retryAfter(resp.Header.Get("Retry-After")),
			Free:       true,
		}
	}
	var out struct {
		Choices []struct {
			Message      oaMessage `json:"message"`
			FinishReason string    `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Choices) == 0 {
		return Response{}, &Error{Msg: m.clean(fmt.Sprintf("unreadable model answer: %s", data)), Transient: true}
	}
	c := out.Choices[0]
	res := Response{Message: Message{Role: Assistant}, Stop: StopEnd}
	if c.Message.Content != nil {
		res.Message.Text = *c.Message.Content
	}
	switch c.FinishReason {
	case "length":
		res.Stop = StopLength
	case "content_filter":
		res.Stop = StopRefusal
	}
	// A call cut by the output limit is not one to run.
	if res.Stop == StopEnd && len(c.Message.ToolCalls) > 0 {
		res.Stop = StopTools
		for _, t := range c.Message.ToolCalls {
			res.Message.Calls = append(res.Message.Calls, ToolCall{ID: t.ID, Name: t.Function.Name, Args: t.Function.Arguments})
		}
	}
	if u := out.Usage; u != nil && u.Prompt+u.Completion > 0 {
		res.Usage = Usage{Input: u.Prompt, Output: u.Completion, Known: true}
	}
	return res, nil
}

// clean makes a provider's words fit for a log: one short line, without the key.
func (m *openAI) clean(s string) string {
	if m.key != "" {
		s = strings.ReplaceAll(s, m.key, "***")
	}
	return short(s)
}

func short(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return string(r)
}

func retryAfter(h string) time.Duration {
	if n, err := strconv.Atoi(h); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 0
}
