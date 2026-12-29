package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"cairn/internal/model"
	"cairn/internal/tool"
)

// script is a model that says what it is told to, in order.
type script struct {
	turns []model.Response
	seen  []model.Request
}

func (s *script) Caps() model.Caps { return model.Caps{Tools: true, OutputLimit: true} }
func (s *script) Complete(_ context.Context, r model.Request) (model.Response, error) {
	s.seen = append(s.seen, r)
	if len(s.turns) == 0 {
		return model.Response{}, &model.Error{Msg: "script over"}
	}
	t := s.turns[0]
	s.turns = s.turns[1:]
	return t, nil
}

func say(text string) model.Response {
	return model.Response{Message: model.Message{Role: model.Assistant, Text: text}, Usage: model.Usage{Input: 10, Output: 5, Known: true}, Stop: model.StopEnd}
}

func use(calls ...model.ToolCall) model.Response {
	r := say("")
	r.Message.Calls, r.Stop = calls, model.StopTools
	return r
}

const good = `{"answer":"ok","sources":[{"ref":"exp-1"}]}`

func newTask(t *testing.T) *Task {
	t.Helper()
	tk := &Task{
		Agent: Definition{Name: "a", Model: "m", MaxOutput: 100, Instructions: "Answer."},
		Contract: Contract{Name: "c", Verify: []string{"sources_grounded"}, Schema: json.RawMessage(
			`{"type":"object","properties":{"answer":{"type":"string"},"sources":{"type":"array","items":{"type":"object"}}},"required":["answer","sources"],"additionalProperties":false}`)},
		Objective: "Do it", Context: []tool.Item{{ID: "exp-1", Type: "experiment", Version: 1, Content: json.RawMessage(`{"loss":0.42}`)}},
		Tools:  []string{"look", "write"},
		Limits: Limits{MaxTokens: 100_000, MaxRuntimeSec: 60, MaxToolCalls: 3},
	}
	if err := tk.Contract.Compile(); err != nil {
		t.Fatal(err)
	}
	return tk
}

type runs struct{ look, write int }

func env(t *testing.T, m model.Model, n *runs) Env {
	t.Helper()
	r := tool.Registry{}
	obj := json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`)
	for _, x := range []tool.Tool{
		{Name: "look", Schema: obj, Effect: tool.Read, Run: func(context.Context, tool.Env, json.RawMessage) (string, error) { n.look++; return "seen-in-tool", nil }},
		{Name: "write", Schema: obj, Effect: tool.Write, Run: func(context.Context, tool.Env, json.RawMessage) (string, error) { n.write++; return "done", nil }},
		{Name: "secret", Schema: obj, Effect: tool.Read, Run: func(context.Context, tool.Env, json.RawMessage) (string, error) {
			t.Error("a tool that was not granted ran")
			return "", nil
		}},
	} {
		if err := r.Add(x); err != nil {
			t.Fatal(err)
		}
	}
	return Env{Model: m, Tools: r}
}

func code(err error) string {
	var f *Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

var q = `{"q":"x"}`

func TestLoopUsesToolsThenAnswers(t *testing.T) {
	// Both calls carry the same id, as some local servers do.
	m := &script{turns: []model.Response{use(model.ToolCall{ID: "c", Name: "look", Args: q}, model.ToolCall{ID: "c", Name: "secret", Args: q}),
		say("```json\n" + `{"answer":"ok","sources":[{"ref":"seen-in-tool"}]}` + "\n```")}}
	var n runs
	var log []Step
	out, err := Run(context.Background(), env(t, m, &n), newTask(t), nil, func(s Step) error { log = append(log, s); return nil })
	if err != nil || n.look != 1 || !strings.Contains(string(out), "seen-in-tool") {
		t.Fatalf("%s %v %+v", out, err, n)
	}
	last := m.seen[1].Messages
	if !last[len(last)-1].IsError || !strings.Contains(last[len(last)-1].Text, "not available") {
		t.Fatalf("the refused tool must be answered: %+v", last)
	}
	if s := Sum(log); s.Input != 20 || s.Output != 10 || s.ToolCalls != 2 || s.Unknown {
		t.Fatalf("%+v", s)
	}
}

// Wherever a run is cut, going on from its log gives the same answer, and no
// finished step runs twice.
func TestResumeFromEveryStep(t *testing.T) {
	turns := func() []model.Response {
		return []model.Response{use(model.ToolCall{ID: "1", Name: "look", Args: q}), say(`{"answer":1}`), say(good)}
	}
	var full []Step
	var n runs
	if _, err := Run(context.Background(), env(t, &script{turns: turns()}, &n), newTask(t), nil, func(s Step) error { full = append(full, s); return nil }); err != nil {
		t.Fatal(err)
	}
	for cut := range len(full) + 1 {
		// Through JSON, as the log on disk is.
		var log []Step
		raw, _ := json.Marshal(full[:cut])
		if err := json.Unmarshal(raw, &log); err != nil {
			t.Fatal(err)
		}
		ended, looked := 0, 0
		for _, s := range log {
			if s.Type == ModelFinished {
				ended++
			}
			if s.Type == ToolFinished {
				looked++
			}
		}
		n = runs{}
		m := &script{turns: turns()[ended:]}
		out, err := Run(context.Background(), env(t, m, &n), newTask(t), log, func(Step) error { return nil })
		if err != nil || string(out) != good {
			t.Fatalf("cut at %d: %s %v", cut, out, err)
		}
		if len(m.seen) != 3-ended || n.look != 1-looked {
			t.Fatalf("cut at %d: %d model calls, %d tool runs", cut, len(m.seen), n.look)
		}
	}
}

func TestWriteToolIsNeverRunTwice(t *testing.T) {
	turn := use(model.ToolCall{ID: "1", Name: "write", Args: q})
	log := []Step{{ModelStarted, StepData{}}, {ModelFinished, StepData{Message: &turn.Message, Usage: &turn.Usage}}, {ToolStarted, StepData{Tool: "write"}}}
	var n runs
	_, err := Run(context.Background(), env(t, &script{turns: []model.Response{say(good)}}, &n), newTask(t), log, func(Step) error { return nil })
	if code(err) != ToolUncertain || n.write != 0 {
		t.Fatalf("%v %+v", err, n)
	}
}

func TestBudgets(t *testing.T) {
	none := func(Step) error { return nil }
	var n runs
	tk := newTask(t)
	tk.Limits.MaxTokens = 50
	m := &script{turns: []model.Response{say(good)}}
	if _, err := Run(context.Background(), env(t, m, &n), tk, nil, none); code(err) != BudgetTokens || len(m.seen) != 0 {
		t.Fatalf("a call that cannot fit must not be made: %v", err)
	}

	// The provider counts more than allowed: the answer is not accepted.
	tk = newTask(t)
	r := say(good)
	r.Usage.Input = 1_000_000
	if _, err := Run(context.Background(), env(t, &script{turns: []model.Response{r}}, &n), tk, nil, none); code(err) != BudgetTokens {
		t.Fatal(err)
	}

	tk = newTask(t)
	tk.Limits.MaxToolCalls = 1
	c := use(model.ToolCall{ID: "1", Name: "look", Args: q}, model.ToolCall{ID: "2", Name: "look", Args: q})
	if _, err := Run(context.Background(), env(t, &script{turns: []model.Response{c}}, &n), tk, nil, none); code(err) != BudgetTools {
		t.Fatal(err)
	}

	// A cost limit shortens the answer allowed, then stops the job.
	tk = newTask(t)
	limit := 0.0008 // 80 tokens out at this price, the input being free
	tk.Limits.MaxCostEUR = &limit
	m = &script{turns: []model.Response{say(good)}}
	e := env(t, m, &n)
	e.Price = &model.Price{Input: 0, Output: 10}
	if _, err := Run(context.Background(), e, tk, nil, none); err != nil || m.seen[0].MaxOutput != 80 {
		t.Fatalf("%v, output cap %+v", err, m.seen)
	}
	limit = 0.0001
	if _, err := Run(context.Background(), e, tk, nil, none); code(err) != BudgetCost {
		t.Fatal(err)
	}
}

func TestLostCallIsUnknownNotZero(t *testing.T) {
	turn := say("x")
	s := Sum([]Step{{ModelStarted, StepData{ReservedIn: 500, ReservedOut: 100}}, {ModelStarted, StepData{}}, {ModelFinished, StepData{Message: &turn.Message, Usage: &turn.Usage}}})
	if !s.Unknown || s.budgetIn != 510 || s.budgetOut != 105 {
		t.Fatalf("%+v", s)
	}
	// Turned down by the provider: nothing was lost.
	if s := Sum([]Step{{ModelStarted, StepData{ReservedIn: 500}}, {ModelFailed, StepData{}}}); s.Unknown || s.budgetIn != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestInventedSourceIsRejected(t *testing.T) {
	bad := `{"answer":"ok","sources":[{"ref":"https://example.org/paper"}]}`
	m := &script{turns: []model.Response{say(bad), say(good)}}
	var n runs
	out, err := Run(context.Background(), env(t, m, &n), newTask(t), nil, func(Step) error { return nil })
	if err != nil || string(out) != good || len(m.seen) != 2 {
		t.Fatalf("%s %v", out, err)
	}
	m = &script{turns: []model.Response{say(bad), say(bad), say(bad), say(good)}}
	if _, err := Run(context.Background(), env(t, m, &n), newTask(t), nil, func(Step) error { return nil }); code(err) != InvalidOutput {
		t.Fatal(err)
	}
}

func TestParseDefinition(t *testing.T) {
	d, err := ParseDefinition("reviewer", "---\nmodel: m\ntools: a, b\n---\nDo.\n")
	if err != nil || len(d.Tools) != 2 || d.MaxOutput != defaultMaxOutput || d.Instructions != "Do." {
		t.Fatalf("%+v %v", d, err)
	}
	for _, bad := range []string{"no front", "---\nmodel: m\ntool: a\n---\nDo.", "---\ntools: a\n---\nDo.", "---\nmodel: m\n---\n"} {
		if _, err := ParseDefinition("x", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestEstimate(t *testing.T) {
	// Measured with Qwen2.5's tokenizer: 8 tokens for "0.4123, ", one a byte.
	if n := estimate(strings.Repeat("0.4123, ", 1000)); n < 6000 {
		t.Fatalf("%d tokens guessed for 8000", n)
	}
	// The provider counted three times the guess: the next guess follows.
	c := use(model.ToolCall{ID: "1", Name: "look", Args: q})
	var log []Step
	var n runs
	tk := newTask(t)
	m := &script{turns: []model.Response{c, say(good)}}
	e := env(t, m, &n)
	_, _ = Run(context.Background(), e, tk, nil, func(s Step) error {
		if s.Type == ModelFinished && len(log) == 1 {
			s.Data.Usage.Input = 3 * log[0].Data.ReservedIn
		}
		log = append(log, s)
		return nil
	})
	first, second := log[0].Data.ReservedIn, log[4].Data.ReservedIn
	if log[4].Type != ModelStarted || second < 3*first {
		t.Fatalf("%d then %d", first, second)
	}
}

// With a cost limit, input is counted at one token a byte: a call that could
// cost too much is not made, even when the likely figure would fit.
func TestCostBoundsInput(t *testing.T) {
	tk := newTask(t)
	tk.Limits.MaxTokens = 1_000_000
	e := env(t, &script{turns: []model.Response{say(good)}}, new(runs))
	e.Price = &model.Price{Input: 1}
	limit := 0.0025 // 2,500 tokens: more than the guess, less than the bound
	tk.Limits.MaxCostEUR = &limit
	_, err := Run(context.Background(), e, tk, nil, func(s Step) error {
		t.Errorf("%s was logged", s.Type)
		return nil
	})
	var f *Failure
	if !errors.As(err, &f) || f.Code != BudgetCost {
		t.Fatal(err)
	}
	limit = 0.01
	if _, err := Run(context.Background(), e, tk, nil, func(Step) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
