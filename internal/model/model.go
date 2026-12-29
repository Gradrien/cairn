// Package model is the runtime's gateway to language models. A Model answers
// one request; the agent loop, the budgets and the retries live above it, so
// a provider is only a translation.
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

const (
	User      = "user"
	Assistant = "assistant"
	Tool      = "tool"
)

// Message is one turn. Calls is set on assistant turns that ask for tools;
// CallID and IsError on the tool turns that answer them.
type Message struct {
	Role    string     `json:"role"`
	Text    string     `json:"text,omitempty"`
	Calls   []ToolCall `json:"calls,omitempty"`
	CallID  string     `json:"call_id,omitempty"`
	IsError bool       `json:"is_error,omitempty"`
}

// ToolCall is a tool the model asks for. Args is what the model wrote: it may
// not be valid JSON, the loop checks it.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"`
}

// ToolDef is a tool offered to the model.
type ToolDef struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type Request struct {
	System    string
	Messages  []Message
	Tools     []ToolDef
	MaxOutput int64
}

// Usage is what the provider says the call consumed. Known is false when it
// said nothing: the figures are then unknown, not zero.
type Usage struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
	Known  bool  `json:"known"`
}

// Why the model stopped.
const (
	StopEnd     = "end"
	StopTools   = "tools"
	StopLength  = "length"
	StopRefusal = "refusal"
)

type Response struct {
	Message Message
	Usage   Usage
	Stop    string
}

// Caps is what a provider can do; a job that needs more is refused when it is
// submitted, not halfway.
type Caps struct {
	Tools bool
	// OutputLimit: the provider enforces Request.MaxOutput. Without it a token
	// or cost budget can only be checked after the call.
	OutputLimit bool
}

type Model interface {
	Complete(ctx context.Context, r Request) (Response, error)
	Caps() Caps
}

// Error is a failed call. Transient ones are worth another attempt later.
type Error struct {
	Msg        string
	Transient  bool
	RetryAfter time.Duration
	// Free: the provider turned the call down before running it, so nothing
	// was consumed. Otherwise what it consumed is unknown.
	Free bool
}

func (e *Error) Error() string { return e.Msg }

// Price is in euros per million tokens. There is no default: a price cairn
// was not given makes the cost unknown.
type Price struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
}

func (p Price) Cost(in, out int64) float64 {
	return (float64(in)*p.Input + float64(out)*p.Output) / 1e6
}

// Config describes one model of the runtime's config file.
type Config struct {
	// Provider is "openai" (any server speaking the Chat Completions API:
	// Ollama, llama.cpp, vLLM, Mistral, OpenAI…) or "claude-cli" (Claude Code
	// in print mode, with the login it already has).
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"base_url,omitempty"`
	// APIKeyEnv names the environment variable holding the key: the key itself
	// never goes in the config.
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// MaxTokensField is the request field that caps the output: "max_tokens"
	// unless the server wants "max_completion_tokens".
	MaxTokensField string `json:"max_tokens_field,omitempty"`
	Price          *Price `json:"price_eur_per_mtok,omitempty"`
}

// New builds the provider c describes.
func New(c Config) (Model, error) {
	if c.Model == "" {
		return nil, fmt.Errorf("model is missing")
	}
	switch c.Provider {
	case "openai":
		return newOpenAI(c)
	case "claude-cli":
		return claudeCLI{model: c.Model, bin: "claude"}, nil
	}
	return nil, fmt.Errorf("unknown provider %q (openai or claude-cli)", c.Provider)
}
