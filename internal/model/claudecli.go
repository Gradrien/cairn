package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"time"
)

// claudeCLI asks Claude Code in print mode, with the login it already has. It
// is used as a plain model: no tools, no project settings, no hooks. Claude
// Code runs its own tools in its own loop, which cairn could neither authorize
// call by call nor resume; jobs that need tools go to another provider.
type claudeCLI struct{ model, bin string }

func (c claudeCLI) Caps() Caps { return Caps{} }

func (c claudeCLI) Complete(ctx context.Context, r Request) (Response, error) {
	cmd := exec.CommandContext(ctx, c.bin, "-p", "--output-format", "json", "--model", c.model,
		"--system-prompt", r.System, "--tools", "", "--safe-mode", "--strict-mcp-config", "--no-session-persistence")
	cmd.WaitDelay = 5 * time.Second
	// The conversation goes through stdin: argv shows in ps, and is bounded.
	cmd.Stdin = strings.NewReader(transcript(r.Messages))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		return Response{}, ctx.Err()
	}
	var res struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
		Usage   *struct {
			Input      int64 `json:"input_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			Output     int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if jerr := json.Unmarshal(out.Bytes(), &res); jerr != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return Response{}, &Error{Msg: "claude is not in the PATH", Free: true}
		}
		return Response{}, &Error{Msg: short(fmt.Sprintf("claude: %v %s", err, errb.String())), Transient: true}
	}
	if res.IsError || err != nil {
		return Response{}, &Error{Msg: short("claude: " + res.Result), Transient: true}
	}
	a := Response{Message: Message{Role: Assistant, Text: res.Result}, Stop: StopEnd}
	if u := res.Usage; u != nil {
		a.Usage = Usage{Input: u.Input + u.CacheRead + u.CacheWrite, Output: u.Output, Known: true}
	}
	return a, nil
}

// transcript writes the conversation as one prompt: a print-mode run has a
// single turn.
func transcript(ms []Message) string {
	if len(ms) == 1 {
		return ms[0].Text
	}
	var b strings.Builder
	for _, m := range ms {
		fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", m.Role, m.Text, m.Role)
	}
	return b.String()
}
