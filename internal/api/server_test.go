package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"cairn/internal/agent"
	"cairn/internal/jobs"
	"cairn/internal/model"
	"cairn/internal/schema"
	"cairn/internal/tool"
)

// The schemas in testdata/odyssey are Odyssey's, copied as they are: every
// answer of the API is held against them.
func fits(t *testing.T, name string, doc []byte) {
	t.Helper()
	raw, err := os.ReadFile("testdata/odyssey/" + name + ".schema.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := schema.Compile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(s, doc); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, doc)
	}
}

type fake func(context.Context, model.Request) (model.Response, error)

func (fake) Caps() model.Caps { return model.Caps{Tools: true, OutputLimit: true} }
func (f fake) Complete(ctx context.Context, r model.Request) (model.Response, error) {
	return f(ctx, r)
}

const answer = `{"summary":"s","findings":[{"statement":"x","kind":"observation","sources":[{"label":"l","ref":"exp-fixture","kind":"context","claim":"c"}]}],
"proposed_changes":[{"id":"rec-1","target_type":"skill_assessment","target_id":null,"expected_version":null,"operation":"create",
"patch":{"skill_id":"s","level":2,"rationale":"r","evidence_ids":[]},"rationale":"r","sources":[{"label":"l","ref":"exp-fixture","kind":"context","claim":"c"}]}]}`

type rig struct {
	t   *testing.T
	url string
}

func start(t *testing.T, f fake) rig {
	t.Helper()
	def, err := os.ReadFile("../../examples/odyssey/agents/reviewer.md")
	if err != nil {
		t.Fatal(err)
	}
	reviewer, err := agent.ParseDefinition("reviewer", string(def))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../examples/odyssey/contracts/odyssey-recommendation-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	c := agent.Contract{Name: "odyssey-recommendation-v1"}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if err := c.Compile(); err != nil {
		t.Fatal(err)
	}
	o := jobs.Options{Dir: t.TempDir(), Version: "test", Workers: 1, MaxQueued: 5, TTL: time.Hour, Attempts: 1, Backoff: time.Millisecond,
		Limits: agent.Limits{MaxTokens: 100_000, MaxRuntimeSec: 60, MaxToolCalls: 5},
		Agents: map[string]agent.Definition{"reviewer": reviewer}, Contracts: map[string]agent.Contract{c.Name: c},
		Models: map[string]jobs.ModelEntry{"default": {Model: f, Price: &model.Price{Input: 1, Output: 2}}}, Tools: tool.Builtin()}
	m, err := jobs.Open(o)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Jobs: m, Models: o.Models, Caps: NewCapabilities(o), Clients: []Client{
		{"odyssey", HashToken("tok-o"), []string{"test-workspace"}}, {"other", HashToken("tok-x"), []string{"elsewhere"}}}}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); m.Close() })
	return rig{t, h.URL}
}

func (r rig) do(method, path, token, body string) (int, []byte) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.url+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

// fixture is Odyssey's example request, with a budget the task fits in.
func fixture(t *testing.T) string {
	raw, err := os.ReadFile("testdata/odyssey/job-request.json")
	if err != nil {
		t.Fatal(err)
	}
	fits(t, "job-request", raw)
	return strings.Replace(string(raw), `"max_tokens": 1000`, `"max_tokens": 20000`, 1)
}

func (r rig) submit(body string) string {
	r.t.Helper()
	code, data := r.do("POST", "/v1/jobs", "tok-o", body)
	var a struct {
		ID string `json:"job_id"`
	}
	if json.Unmarshal(data, &a) != nil || code != 202 {
		r.t.Fatalf("%d %s", code, data)
	}
	return a.ID
}

// until follows a job, holding every state it goes through against the schema.
func (r rig) until(id string, want jobs.State) Result {
	r.t.Helper()
	seq := 0
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		_, data := r.do("GET", "/v1/jobs/"+id, "tok-o", "")
		fits(r.t, "job-result", data)
		var j Result
		_ = json.Unmarshal(data, &j)
		if j.Sequence < seq {
			r.t.Fatal("the sequence went back")
		}
		seq = j.Sequence
		if j.State == want {
			return j
		}
	}
	r.t.Fatalf("job never got %s", want)
	return Result{}
}

func TestOdysseyContract(t *testing.T) {
	r := start(t, func(context.Context, model.Request) (model.Response, error) {
		return model.Response{Message: model.Message{Role: model.Assistant, Text: answer}, Usage: model.Usage{Input: 1000, Output: 500, Known: true}, Stop: model.StopEnd}, nil
	})
	code, data := r.do("GET", "/v1/capabilities", "tok-o", "")
	if fits(t, "capabilities", data); code != 200 {
		t.Fatal(code)
	}
	body := fixture(t)
	id := r.submit(body)
	j := r.until(id, jobs.Succeeded)
	if *j.Usage.InputTokens != 1000 || *j.Usage.CostEUR != 0.002 || j.Usage.CostKind != "estimated" || *j.Usage.ToolCalls != 0 {
		t.Fatalf("%+v", j.Usage)
	}
	if again := r.submit(body); again != id {
		t.Fatal("the same request made a second job")
	}
	if code, _ := r.do("POST", "/v1/jobs", "tok-o", strings.Replace(body, "synthétique", "autre", 1)); code != 409 {
		t.Fatal(code)
	}
	// The events carry figures, never what was said.
	_, data = r.do("GET", "/v1/jobs/"+id+"/events?after=2", "tok-o", "")
	if s := string(data); !strings.Contains(s, `"seq":3`) || strings.Contains(s, `"seq":2`) || strings.Contains(s, "exp-fixture") {
		t.Fatal(s)
	}
}

func TestFixtureBudgetIsTooSmall(t *testing.T) {
	r := start(t, func(context.Context, model.Request) (model.Response, error) {
		t.Error("called over budget")
		return model.Response{}, nil
	})
	raw, _ := os.ReadFile("testdata/odyssey/job-request.json")
	// Odyssey's own example allows 1000 tokens: its answer schema alone is more.
	if j := r.until(r.submit(string(raw)), jobs.Failed); j.Error.Code != agent.BudgetTokens {
		t.Fatalf("%+v", j.Error)
	}
}

func TestCancelAndUnknownUsage(t *testing.T) {
	started := make(chan struct{}, 1)
	r := start(t, func(ctx context.Context, _ model.Request) (model.Response, error) {
		started <- struct{}{}
		<-ctx.Done()
		return model.Response{}, ctx.Err()
	})
	id := r.submit(fixture(t))
	<-started
	for range 2 {
		if code, data := r.do("POST", "/v1/jobs/"+id+"/cancel", "tok-o", ""); code != 200 {
			t.Fatalf("%d %s", code, data)
		}
	}
	if j := r.until(id, jobs.Cancelled); j.Usage.InputTokens != nil || j.Usage.CostEUR != nil || j.Usage.CostKind != "unknown" {
		t.Fatalf("%+v", j.Usage)
	}
}

func TestAccess(t *testing.T) {
	r := start(t, func(ctx context.Context, _ model.Request) (model.Response, error) {
		<-ctx.Done()
		return model.Response{}, ctx.Err()
	})
	body := fixture(t)
	id := r.submit(body)
	for _, c := range []struct {
		method, path, token, body string
		want                      int
	}{
		{"GET", "/v1/jobs/" + id, "", "", 401},
		{"GET", "/v1/capabilities", "wrong", "", 401},
		{"GET", "/v1/jobs/" + id, "tok-x", "", 404}, // another workspace: it does not exist
		{"POST", "/v1/jobs/" + id + "/cancel", "tok-x", "", 404},
		{"GET", "/v1/jobs/" + id + "/events", "tok-x", "", 404},
		{"POST", "/v1/jobs", "tok-x", body, 403},
		{"POST", "/v1/jobs", "tok-o", strings.Replace(body, `"role"`, `"extra": 1, "role"`, 1), 422},
		{"POST", "/v1/jobs", "tok-o", body + "{}", 422},
		{"POST", "/v1/jobs", "tok-o", `{"objective":"` + strings.Repeat("x", maxBody) + `"}`, 413},
		{"GET", "/v1/jobs/../../etc/passwd", "tok-o", "", 404},
	} {
		if code, data := r.do(c.method, c.path, c.token, c.body); code != c.want {
			t.Errorf("%s %s: %d, want %d: %s", c.method, c.path, code, c.want, data)
		}
	}
	if _, data := r.do("GET", "/v1/jobs", "tok-x", ""); strings.Contains(string(data), id) {
		t.Fatal("the list shows another workspace's job")
	}
}
