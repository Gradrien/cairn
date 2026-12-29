// Package api exposes the jobs over HTTP: the one door of the runtime, for
// cairn's own commands as for any other client.
package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"cairn/internal/jobs"
)

// Client is who may call: a token, known by its hash, and the workspaces it
// sees. "*" is every workspace.
type Client struct {
	Name        string   `json:"name"`
	TokenSHA256 string   `json:"token_sha256"`
	Workspaces  []string `json:"workspaces"`
}

func (c Client) sees(ws string) bool {
	return slices.Contains(c.Workspaces, "*") || slices.Contains(c.Workspaces, ws)
}

// HashToken is how a token is kept.
func HashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Capabilities tells clients what they can count on. Only what works is
// listed: approvals, schedules, memory and callbacks are not there.
type Capabilities struct {
	ProtocolVersion string    `json:"protocol_version"`
	RuntimeVersion  string    `json:"runtime_version"`
	Capabilities    []string  `json:"capabilities"`
	Limits          CapLimits `json:"limits"`
}

type CapLimits struct {
	MaxTokens     int64 `json:"max_tokens"`
	MaxRuntimeSec int64 `json:"max_runtime_sec"`
	MaxToolCalls  int   `json:"max_tool_calls"`
	HardCostLimit bool  `json:"hard_cost_limit"`
}

var offered = []string{"jobs.async", "jobs.cancel", "jobs.checkpoint", "jobs.events", "tools.scoped", "usage.reported"}

// Usage of a job. What is not known is null, never zero.
type Usage struct {
	InputTokens  *int64   `json:"input_tokens"`
	OutputTokens *int64   `json:"output_tokens"`
	CostEUR      *float64 `json:"cost_eur"`
	CostKind     string   `json:"cost_kind"`
	DurationMS   *int64   `json:"duration_ms"`
	ToolCalls    *int     `json:"tool_calls"`
}

// Result is a job as clients see it, whatever its state.
type Result struct {
	ProtocolVersion string          `json:"protocol_version"`
	JobID           string          `json:"job_id"`
	RequestID       string          `json:"request_id"`
	CorrelationID   string          `json:"correlation_id"`
	Sequence        int             `json:"sequence"`
	State           jobs.State      `json:"state"`
	StartedAt       *time.Time      `json:"started_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	Output          json.RawMessage `json:"output"`
	Usage           Usage           `json:"usage"`
	Error           *jobs.Problem   `json:"error"`
}

// Event is a job's event without what was said: contents stay on the runtime.
type Event struct {
	Seq  int            `json:"seq"`
	At   time.Time      `json:"at"`
	Type string         `json:"type"`
	Info map[string]any `json:"info,omitempty"`
}

type errorBody struct {
	Error jobs.Problem `json:"error"`
}

const maxBody = 4 << 20

type Server struct {
	Jobs    *jobs.Manager
	Clients []Client
	Models  map[string]jobs.ModelEntry
	Caps    Capabilities
}

// NewCapabilities describes a runtime made of o.
func NewCapabilities(o jobs.Options) Capabilities {
	// A cost limit is only promised when it holds on every model.
	hard := len(o.Models) > 0
	for _, e := range o.Models {
		hard = hard && e.Price != nil && e.Model.Caps().OutputLimit
	}
	return Capabilities{jobs.Protocol, o.Version, offered,
		CapLimits{o.Limits.MaxTokens, o.Limits.MaxRuntimeSec, o.Limits.MaxToolCalls, hard}}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /v1/capabilities", s.auth(func(w http.ResponseWriter, _ *http.Request, _ Client) { reply(w, 200, s.Caps) }))
	mux.HandleFunc("POST /v1/jobs", s.auth(s.submit))
	mux.HandleFunc("GET /v1/jobs", s.auth(s.list))
	mux.HandleFunc("GET /v1/jobs/{id}", s.auth(s.withJob(func(w http.ResponseWriter, _ *http.Request, j jobs.Job) { reply(w, 200, s.result(j)) })))
	mux.HandleFunc("POST /v1/jobs/{id}/cancel", s.auth(s.withJob(s.cancel)))
	mux.HandleFunc("GET /v1/jobs/{id}/events", s.auth(s.withJob(s.events)))
	return mux
}

func (s *Server) auth(next func(http.ResponseWriter, *http.Request, Client)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const scheme = "Bearer "
		if h := r.Header.Get("Authorization"); len(h) > len(scheme) && h[:len(scheme)] == scheme {
			sum := []byte(HashToken(h[len(scheme):]))
			for _, c := range s.Clients {
				if subtle.ConstantTimeCompare(sum, []byte(c.TokenSHA256)) == 1 {
					next(w, r, c)
					return
				}
			}
		}
		fail(w, 401, "unauthorized", "a valid bearer token is needed")
	}
}

// withJob finds the job; one the client may not see does not exist for it.
func (s *Server) withJob(next func(http.ResponseWriter, *http.Request, jobs.Job)) func(http.ResponseWriter, *http.Request, Client) {
	return func(w http.ResponseWriter, r *http.Request, c Client) {
		j, err := s.Jobs.Get(r.PathValue("id"))
		if err != nil || !c.sees(j.Request.WorkspaceID) {
			fail(w, 404, "not_found", "no such job")
			return
		}
		next(w, r, j)
	}
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request, c Client) {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	d.DisallowUnknownFields() // a field we would ignore is a promise we would break
	var req jobs.Request
	if err := d.Decode(&req); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			fail(w, 413, "too_large", "the request is too large")
			return
		}
		fail(w, 422, "invalid_request", err.Error())
		return
	}
	if _, err := d.Token(); err != io.EOF {
		fail(w, 422, "invalid_request", "more than one JSON document")
		return
	}
	if k := r.Header.Get("Idempotency-Key"); k != "" && k != req.RequestID {
		fail(w, 422, "invalid_request", "Idempotency-Key and request_id differ")
		return
	}
	if !c.sees(req.WorkspaceID) {
		fail(w, 403, "workspace_forbidden", "this client has no access to that workspace")
		return
	}
	j, _, err := s.Jobs.Submit(c.Name, req)
	var inv *jobs.Invalid
	var conf *jobs.Conflict
	var busy *jobs.Busy
	switch {
	case err == nil:
		w.Header().Set("Location", "/v1/jobs/"+j.ID)
		reply(w, 202, map[string]any{"job_id": j.ID, "request_id": req.RequestID, "state": j.State})
	case errors.As(err, &inv):
		fail(w, 422, inv.Code, inv.Msg)
	case errors.As(err, &conf):
		fail(w, 409, "request_id_conflict", conf.Msg)
	case errors.As(err, &busy):
		w.Header().Set("Retry-After", "10")
		fail(w, 429, "busy", busy.Msg)
	default:
		fail(w, 503, "unavailable", "the job could not be recorded")
	}
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, c Client) {
	state := jobs.State(r.URL.Query().Get("state"))
	out := []map[string]any{}
	for _, j := range s.Jobs.List() {
		if !c.sees(j.Request.WorkspaceID) || state != "" && j.State != state {
			continue
		}
		if len(out) == 200 {
			break
		}
		out = append(out, map[string]any{"job_id": j.ID, "request_id": j.Request.RequestID, "workspace_id": j.Request.WorkspaceID,
			"role": j.Request.Role, "state": j.State, "sequence": j.Seq, "created_at": j.CreatedAt, "updated_at": j.UpdatedAt})
	}
	reply(w, 200, map[string]any{"jobs": out})
}

func (s *Server) cancel(w http.ResponseWriter, _ *http.Request, j jobs.Job) {
	j, err := s.Jobs.Cancel(j.ID)
	if err != nil {
		fail(w, 503, "unavailable", "the cancellation could not be recorded")
		return
	}
	reply(w, 200, map[string]any{"job_id": j.ID, "request_id": j.Request.RequestID, "state": j.State})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, j jobs.Job) {
	after := 0
	if q := r.URL.Query().Get("after"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 0 {
			fail(w, 422, "invalid_request", "after is the last sequence you have")
			return
		}
		after = n
	}
	es, err := s.Jobs.Events(j.ID, after)
	if err != nil {
		fail(w, 503, "unavailable", "the events cannot be read")
		return
	}
	out := []Event{}
	for _, e := range es {
		out = append(out, public(e))
	}
	reply(w, 200, map[string]any{"job_id": j.ID, "events": out})
}

// public keeps the figures of an event and leaves out every content.
func public(e jobs.Event) Event {
	p := Event{Seq: e.Seq, At: e.At, Type: e.Type, Info: map[string]any{}}
	var raw map[string]any
	_ = json.Unmarshal(e.Data, &raw)
	for _, k := range []string{"n", "crash", "code", "retry_at", "reserved_in", "reserved_out", "usage", "stop", "tool", "is_error", "ms"} {
		if v, ok := raw[k]; ok {
			p.Info[k] = v
		}
	}
	return p
}

func (s *Server) result(j jobs.Job) Result {
	r := Result{ProtocolVersion: jobs.Protocol, JobID: j.ID, RequestID: j.Request.RequestID, CorrelationID: j.Request.CorrelationID,
		Sequence: j.Seq, State: j.State, UpdatedAt: j.UpdatedAt, Output: j.Output, Error: j.Problem, Usage: Usage{CostKind: "unknown"}}
	if j.StartedAt.IsZero() {
		return r
	}
	r.StartedAt = &j.StartedAt
	ms, calls := j.Active().Milliseconds(), j.Usage.ToolCalls
	r.Usage.DurationMS, r.Usage.ToolCalls = &ms, &calls
	if u := j.Usage; !u.Unknown && u.Calls > 0 {
		r.Usage.InputTokens, r.Usage.OutputTokens = &u.Input, &u.Output
		if p := s.Models[j.Agent.Model].Price; p != nil {
			// From a price list, not from a bill.
			cost := p.Cost(u.Input, u.Output)
			r.Usage.CostEUR, r.Usage.CostKind = &cost, "estimated"
		}
	}
	return r
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, kind, msg string) {
	reply(w, code, errorBody{jobs.Problem{Code: kind, Message: msg}})
}
