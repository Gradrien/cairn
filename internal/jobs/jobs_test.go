package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cairn/internal/agent"
	"cairn/internal/model"
	"cairn/internal/tool"
)

type fake func(ctx context.Context, r model.Request) (model.Response, error)

func (fake) Caps() model.Caps { return model.Caps{Tools: true, OutputLimit: true} }
func (f fake) Complete(ctx context.Context, r model.Request) (model.Response, error) {
	return f(ctx, r)
}

func ok(context.Context, model.Request) (model.Response, error) {
	return model.Response{Message: model.Message{Role: model.Assistant, Text: `{"answer":"ok"}`}, Usage: model.Usage{Input: 10, Output: 5, Known: true}, Stop: model.StopEnd}, nil
}

// hang waits until it is stopped, and says when it started.
func hang(started chan<- struct{}) fake {
	return func(ctx context.Context, _ model.Request) (model.Response, error) {
		started <- struct{}{}
		<-ctx.Done()
		return model.Response{}, ctx.Err()
	}
}

func options(dir string, f fake) Options {
	return Options{Dir: dir, Version: "test", Workers: 2, MaxQueued: 50, TTL: time.Hour, Attempts: 3, Backoff: time.Millisecond,
		Limits:    agent.Limits{MaxTokens: 100_000, MaxRuntimeSec: 60, MaxToolCalls: 10},
		Agents:    map[string]agent.Definition{"a": {Name: "a", Model: "m", MaxOutput: 100, Instructions: "x", Tools: []string{"context_read"}}},
		Contracts: map[string]agent.Contract{"c": {Name: "c", Schema: json.RawMessage(`{"type":"object","required":["answer"]}`)}},
		Models:    map[string]ModelEntry{"m": {Model: f}}, Tools: tool.Builtin()}
}

func request(id string) Request {
	return Request{ProtocolVersion: "1.0", RequestID: id, CorrelationID: "corr", WorkspaceID: "w", Role: "a", Objective: "x",
		Context: []tool.Item{{Type: "t", ID: "i", Version: 1, Classification: "public", Content: json.RawMessage(`{"a":1,"b":2}`)}},
		Limits:  agent.Limits{MaxTokens: 10_000, MaxRuntimeSec: 30, MaxToolCalls: 1}, OutputContract: "c"}
}

func open(t *testing.T, o Options) *Manager {
	t.Helper()
	m, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func submit(t *testing.T, m *Manager, r Request) Job {
	t.Helper()
	j, _, err := m.Submit("cl", r)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func until(t *testing.T, m *Manager, id string, want State) Job {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		j, err := m.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == want {
			return j
		}
		if j.State.Terminal() || time.Now().After(end) {
			t.Fatalf("job is %s (%+v), want %s", j.State, j.Problem, want)
		}
	}
}

func types(t *testing.T, m *Manager, id string) []string {
	t.Helper()
	es, err := m.Events(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i, e := range es {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d", i+1, e.Seq)
		}
		out = append(out, e.Type)
	}
	return out
}

func TestSubmitIsIdempotent(t *testing.T) {
	var calls atomic.Int32
	o := options(t.TempDir(), func(c context.Context, r model.Request) (model.Response, error) { calls.Add(1); return ok(c, r) })
	m := open(t, o)
	ids := make([]string, 20)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := request("same")
			if i%2 == 1 { // the same document, written otherwise
				r.Context[0].Content = json.RawMessage(`{ "b": 2, "a": 1 }`)
			}
			j, _, err := m.Submit("cl", r)
			if err != nil {
				t.Error(err)
			}
			ids[i] = j.ID
		}()
	}
	wg.Wait()
	if slices.Sort(ids); ids[0] != ids[19] {
		t.Fatalf("several jobs: %v", ids)
	}
	until(t, m, ids[0], Succeeded)
	other := request("same")
	other.Objective = "y"
	var conf *Conflict
	if _, _, err := m.Submit("cl", other); !errors.As(err, &conf) {
		t.Fatal(err)
	}
	if j, created, err := m.Submit("another client", request("same")); err != nil || !created || j.ID == ids[0] {
		t.Fatal("request ids belong to their client", err)
	}
	m.Close()

	// It holds across a restart, whatever became of the config.
	o.Agents = nil
	m = open(t, o)
	j, created, err := m.Submit("cl", request("same"))
	if err != nil || created || j.ID != ids[0] || j.State != Succeeded || string(j.Output) != `{"answer":"ok"}` {
		t.Fatalf("%+v %v %v", j.State, created, err)
	}
	if n := calls.Load(); n > 2 {
		t.Fatalf("%d model calls for two jobs", n)
	}
}

func TestCancel(t *testing.T) {
	started := make(chan struct{}, 9)
	o := options(t.TempDir(), hang(started))
	o.Workers = 1
	m := open(t, o)
	run, wait := submit(t, m, request("1")), submit(t, m, request("2"))
	<-started
	if j, err := m.Cancel(wait.ID); err != nil || j.State != Cancelled {
		t.Fatal(j.State, err)
	}
	for range 2 {
		if _, err := m.Cancel(run.ID); err != nil {
			t.Fatal(err)
		}
	}
	until(t, m, run.ID, Cancelled)
	if got := types(t, m, run.ID); fmt.Sprint(got) != "[job.submitted attempt.started model.started cancel.requested job.cancelled]" {
		t.Fatal(got)
	}
	if j, _ := m.Get(run.ID); !j.Usage.Unknown {
		t.Fatal("a call cut in the middle has an unknown cost")
	}
}

func TestTransientErrorsRetryThenFail(t *testing.T) {
	var n atomic.Int32
	m := open(t, options(t.TempDir(), func(c context.Context, r model.Request) (model.Response, error) {
		if n.Add(1) < 3 {
			return model.Response{}, &model.Error{Msg: "429", Transient: true, Free: true}
		}
		return ok(c, r)
	}))
	j := until(t, m, submit(t, m, request("1")).ID, Succeeded)
	if j.Attempts != 3 || j.Usage.Unknown || j.Usage.Input != 10 {
		t.Fatalf("%+v", j.Usage)
	}
	m = open(t, options(t.TempDir(), func(context.Context, model.Request) (model.Response, error) {
		return model.Response{}, &model.Error{Msg: "down", Transient: true}
	}))
	if j := until(t, m, submit(t, m, request("1")).ID, Failed); j.Attempts != 3 || j.Problem.Code != "model_error" {
		t.Fatalf("%d %+v", j.Attempts, j.Problem)
	}
}

func TestDeadline(t *testing.T) {
	started := make(chan struct{}, 9)
	m := open(t, options(t.TempDir(), hang(started)))
	r := request("1")
	r.Limits.MaxRuntimeSec = 1
	if j := until(t, m, submit(t, m, r).ID, Failed); j.Problem.Code != agent.BudgetRuntime {
		t.Fatalf("%+v", j.Problem)
	}
}

func TestCleanStopResumesWithoutUsingAnAttempt(t *testing.T) {
	dir, started := t.TempDir(), make(chan struct{}, 9)
	m := open(t, options(dir, hang(started)))
	id := submit(t, m, request("1")).ID
	<-started
	if _, err := Open(options(dir, ok)); !errors.Is(err, ErrLocked) {
		t.Fatal("two runtimes on one folder", err)
	}
	m.Close()
	m = open(t, options(dir, ok))
	if j := until(t, m, id, Succeeded); j.Attempts != 1 {
		t.Fatalf("%d attempts", j.Attempts)
	}
}

// crash leaves the folder as a killed process would, with the job running.
func crash(t *testing.T, dir string) string {
	t.Helper()
	started := make(chan struct{}, 9)
	m, err := Open(options(dir, hang(started)))
	if err != nil {
		t.Fatal(err)
	}
	id := submit(t, m, request("1")).ID
	<-started
	data, _ := os.ReadFile(m.store.path(id))
	m.Close()
	// Half a line more: the crash came in the middle of a write.
	if err := os.WriteFile(m.store.path(id), append(data, `{"seq":4,"at":"20`...), 0o600); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCrashResumes(t *testing.T) {
	dir := t.TempDir()
	id := crash(t, dir)
	m := open(t, options(dir, ok))
	j := until(t, m, id, Succeeded)
	if j.Attempts != 2 || !j.Usage.Unknown {
		t.Fatalf("%d attempts, %+v", j.Attempts, j.Usage)
	}
	want := "[job.submitted attempt.started model.started attempt.interrupted attempt.started model.started model.finished job.succeeded]"
	if got := fmt.Sprint(types(t, m, id)); got != want {
		t.Fatal(got)
	}
}

func TestCrashLoopEnds(t *testing.T) {
	dir := t.TempDir()
	id := crash(t, dir)
	o := options(dir, ok)
	o.Attempts = 1
	if j := until(t, open(t, o), id, Failed); j.Problem.Code != "runtime_crashed" {
		t.Fatalf("%+v", j.Problem)
	}
}

func TestOldJobExpires(t *testing.T) {
	dir := t.TempDir()
	id := crash(t, dir)
	o := options(dir, ok)
	o.TTL = time.Nanosecond
	until(t, open(t, o), id, Expired)
}

func TestDamagedLogStopsTheStart(t *testing.T) {
	dir := t.TempDir()
	id := crash(t, dir)
	path := dir + "/jobs/" + id + ".jsonl"
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), `"seq":2`, `"seq":7`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := Open(options(dir, ok)); err == nil {
		m.Close()
		t.Fatal("a job with a hole in its log was accepted")
	}
}

func TestRefusals(t *testing.T) {
	o := options(t.TempDir(), ok)
	o.MaxQueued = 1
	started := make(chan struct{}, 9)
	o.Models["m"] = ModelEntry{Model: hang(started)}
	m := open(t, o)
	cost := 1.0
	for want, change := range map[string]func(*Request){
		"unsupported_protocol":   func(r *Request) { r.ProtocolVersion = "2.0" },
		"invalid_request":        func(r *Request) { r.RequestID = "../x" },
		"unknown_role":           func(r *Request) { r.Role = "b" },
		"unknown_contract":       func(r *Request) { r.OutputContract = "b" },
		"tool_not_allowed":       func(r *Request) { r.Tools = []string{"stats_describe"} }, // exists, but not for this agent
		"limit_too_high":         func(r *Request) { r.Limits.MaxTokens = 1 << 40 },
		"cost_limit_unsupported": func(r *Request) { r.Limits.MaxCostEUR = &cost },
	} {
		r := request("1")
		change(&r)
		_, _, err := m.Submit("cl", r)
		var inv *Invalid
		if !errors.As(err, &inv) || inv.Code != want {
			t.Errorf("%s: %v", want, err)
		}
	}
	submit(t, m, request("1"))
	var busy *Busy
	if _, _, err := m.Submit("cl", request("2")); !errors.As(err, &busy) {
		t.Fatal(err)
	}
}

func TestWorkersAreBounded(t *testing.T) {
	var now, most atomic.Int32
	m := open(t, options(t.TempDir(), func(c context.Context, r model.Request) (model.Response, error) {
		n := now.Add(1)
		for {
			old := most.Load()
			if n <= old || most.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		now.Add(-1)
		return ok(c, r)
	}))
	var ids []string
	for i := range 20 {
		ids = append(ids, submit(t, m, request(fmt.Sprint("r", i))).ID)
	}
	for _, id := range ids {
		until(t, m, id, Succeeded)
	}
	if most.Load() != 2 {
		t.Fatalf("%d at once with 2 workers", most.Load())
	}
}

// What the runtime itself costs, the model answering at once.
func BenchmarkJob(b *testing.B) {
	o := options(b.TempDir(), ok)
	m, err := Open(o)
	if err != nil {
		b.Fatal(err)
	}
	defer m.Close()
	for i := 0; b.Loop(); i++ {
		j, _, err := m.Submit("cl", request(fmt.Sprint("r", i)))
		if err != nil {
			b.Fatal(err)
		}
		for !j.State.Terminal() {
			time.Sleep(20 * time.Microsecond)
			j, _ = m.Get(j.ID)
		}
	}
}

func BenchmarkOpen1000Jobs(b *testing.B) {
	o := options(b.TempDir(), ok)
	o.MaxQueued = 2000
	m, err := Open(o)
	if err != nil {
		b.Fatal(err)
	}
	for i := range 1000 {
		if _, _, err = m.Submit("cl", request(fmt.Sprint("r", i))); err != nil {
			b.Fatal(err)
		}
	}
	for _, j := range m.List() {
		for !j.State.Terminal() {
			time.Sleep(time.Millisecond)
			j, _ = m.Get(j.ID)
		}
	}
	m.Close()
	for b.Loop() {
		m, err := Open(o)
		if err != nil {
			b.Fatal(err)
		}
		m.Close()
	}
}
