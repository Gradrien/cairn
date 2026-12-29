package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	mrand "math/rand/v2"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"cairn/internal/agent"
	"cairn/internal/model"
	"cairn/internal/tool"
)

// Protocol is the version of the request and result envelopes.
const Protocol = "1.0"

// ModelEntry is a model agents can name.
type ModelEntry struct {
	Model model.Model
	Price *model.Price
}

// Options is what a runtime is made of.
type Options struct {
	Dir       string
	Version   string
	Workers   int
	MaxQueued int           // jobs not over yet, running ones included
	TTL       time.Duration // a job older than this is not started any more
	Limits    agent.Limits  // the most a request may ask for (cost aside)
	Attempts  int
	Backoff   time.Duration // before the second attempt; doubles after
	Agents    map[string]agent.Definition
	Contracts map[string]agent.Contract
	Models    map[string]ModelEntry
	Tools     tool.Registry
	Log       *slog.Logger
}

// Errors a client can do something about.
type (
	// Invalid: the request can never be accepted as it is.
	Invalid struct{ Code, Msg string }
	// Conflict: the request id was used for another request.
	Conflict struct{ Msg string }
	// Busy: try again later.
	Busy struct{ Msg string }
)

func (e *Invalid) Error() string  { return e.Msg }
func (e *Conflict) Error() string { return e.Msg }
func (e *Busy) Error() string     { return e.Msg }

var (
	ErrNotFound = errors.New("no such job")
	ErrClosing  = errors.New("the runtime is stopping")
)

// Manager owns the jobs. Every change goes through record, under mu.
type Manager struct {
	o     Options
	store *store

	mu      sync.Mutex
	wake    *sync.Cond
	jobs    map[string]*Job
	byReq   map[string]string // client and request id → job
	ready   []string          // jobs a worker can take, first in first out
	stops   map[string]context.CancelFunc
	closing bool
	wg      sync.WaitGroup
}

// Open takes the folder, reads its jobs back, and starts the workers.
func Open(o Options) (*Manager, error) {
	if o.Workers < 1 || o.MaxQueued < 1 || o.Attempts < 1 || o.TTL <= 0 || o.Backoff <= 0 {
		return nil, errors.New("workers, queue, attempts, ttl and backoff must be positive")
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	st, err := openStore(o.Dir)
	if err != nil {
		return nil, err
	}
	m := &Manager{o: o, store: st, jobs: map[string]*Job{}, byReq: map[string]string{}, stops: map[string]context.CancelFunc{}}
	m.wake = sync.NewCond(&m.mu)
	if err := m.recover(); err != nil {
		st.close()
		return nil, err
	}
	for range o.Workers {
		m.wg.Add(1)
		go m.work()
	}
	return m, nil
}

// recover folds every log and puts back in line what was not over.
func (m *Manager) recover() error {
	ids, err := m.store.ids()
	if err != nil {
		return err
	}
	var open []*Job
	for _, id := range ids {
		events, err := m.store.read(id, true)
		if err == nil && len(events) == 0 {
			// Its very first line was cut: the client was never told of it.
			_ = os.Remove(m.store.path(id))
			continue
		}
		j := &Job{}
		for _, e := range events {
			if err == nil {
				err = j.apply(e)
			}
		}
		if err != nil {
			// Starting without it would let its request run a second time.
			return fmt.Errorf("job %s cannot be read back (%w): repair %s, or move it away", id, err, m.store.path(id))
		}
		m.jobs[id] = j
		m.byReq[reqKey(j.Client, j.Request.RequestID)] = id
		if !j.State.Terminal() {
			open = append(open, j)
		}
	}
	sort.Slice(open, func(a, b int) bool { return open[a].CreatedAt.Before(open[b].CreatedAt) })
	for _, j := range open {
		switch {
		case j.State == CancelRequested:
			err = m.record(j, JobCancelled, nil)
		case j.State == Running:
			m.o.Log.Warn("job cut by a crash", "job_id", j.ID, "attempt", j.Attempts)
			if err = m.record(j, AttemptInterrupted, attemptData{Crash: true}); err == nil && j.Attempts >= m.o.Attempts {
				err = m.record(j, JobFailed, Problem{"runtime_crashed", fmt.Sprintf("the runtime stopped during each of %d attempts", j.Attempts)})
			}
		}
		if err != nil {
			return err
		}
		if !j.State.Terminal() {
			m.enqueue(j)
		}
	}
	return nil
}

func reqKey(client, req string) string { return client + "\x00" + req }

// record writes an event, then applies it: what is in memory is on disk.
func (m *Manager) record(j *Job, typ string, data any) error {
	e := Event{Seq: j.Seq + 1, At: time.Now().UTC(), Type: typ}
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		e.Data = raw
	}
	id := j.ID
	if s, ok := data.(submitted); ok {
		id = s.ID
	}
	next := *j // applied to a copy first: a refused event must not reach the disk
	if err := next.apply(e); err != nil {
		return err
	}
	if err := m.store.append(id, e); err != nil {
		return err
	}
	*j = next
	m.o.Log.Info(typ, "job_id", id, "correlation_id", j.Request.CorrelationID, "seq", e.Seq, "state", string(j.State))
	return nil
}

// Submit accepts a job, or returns the one the same request already made.
func (m *Manager) Submit(client string, r Request) (j Job, created bool, err error) {
	if r.Context == nil {
		r.Context = []tool.Item{}
	}
	if r.Tools == nil {
		r.Tools = []string{}
	}
	digest, err := r.digest()
	if err != nil {
		return Job{}, false, &Invalid{"invalid_request", err.Error()}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return Job{}, false, ErrClosing
	}
	// Known requests first: a retry gets its job back even if the config
	// would not accept it any more.
	if id := m.byReq[reqKey(client, r.RequestID)]; id != "" {
		old := m.jobs[id]
		if old.Digest != digest {
			return Job{}, false, &Conflict{fmt.Sprintf("request_id %q was already used for a different request", r.RequestID)}
		}
		return *old, false, nil
	}
	def, contract, err := m.accept(r)
	if err != nil {
		return Job{}, false, err
	}
	open := 0
	for _, j := range m.jobs {
		if !j.State.Terminal() {
			open++
		}
	}
	if open >= m.o.MaxQueued {
		return Job{}, false, &Busy{fmt.Sprintf("%d jobs are already waiting or running", open)}
	}
	s := submitted{ID: newID(), Client: client, Digest: digest, Runtime: m.o.Version, Request: r, Agent: def, Contract: contract}
	nj := &Job{}
	if err := m.record(nj, Submitted, s); err != nil {
		return Job{}, false, err
	}
	m.jobs[s.ID] = nj
	m.byReq[reqKey(client, r.RequestID)] = s.ID
	m.enqueue(nj)
	return *nj, true, nil
}

// newID sorts by creation time.
func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "job-" + time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b)
}

// accept checks a request against what this runtime can really do: nothing
// is accepted that would be found impossible later.
func (m *Manager) accept(r Request) (agent.Definition, agent.Contract, error) {
	no := func(code, format string, a ...any) (agent.Definition, agent.Contract, error) {
		return agent.Definition{}, agent.Contract{}, &Invalid{code, fmt.Sprintf(format, a...)}
	}
	if r.ProtocolVersion != Protocol {
		return no("unsupported_protocol", "protocol_version %q: this runtime speaks %s", r.ProtocolVersion, Protocol)
	}
	for k, v := range map[string]string{"request_id": r.RequestID, "correlation_id": r.CorrelationID, "workspace_id": r.WorkspaceID} {
		if !agent.Name.MatchString(v) {
			return no("invalid_request", "%s %q is not a valid identifier", k, v)
		}
	}
	if r.Objective == "" {
		return no("invalid_request", "objective is empty")
	}
	seen := map[string]bool{}
	for _, it := range r.Context {
		if !agent.Name.MatchString(it.ID) || !agent.Name.MatchString(it.Type) || seen[it.ID] {
			return no("invalid_request", "context item %q: ids and types are identifiers, and ids are unique", it.ID)
		}
		seen[it.ID] = true
	}
	def, ok := m.o.Agents[r.Role]
	if !ok {
		return no("unknown_role", "no agent %q", r.Role)
	}
	contract, ok := m.o.Contracts[r.OutputContract]
	if !ok {
		return no("unknown_contract", "no output contract %q", r.OutputContract)
	}
	entry := m.o.Models[def.Model]
	if entry.Model == nil {
		return no("unknown_model", "agent %q runs on model %q, which is not configured", r.Role, def.Model)
	}
	caps := entry.Model.Caps()
	for _, t := range r.Tools {
		if m.o.Tools[t] == nil || !slices.Contains(def.Tools, t) {
			return no("tool_not_allowed", "tool %q is not one agent %q may use", t, r.Role)
		}
		if !caps.Tools {
			return no("tools_unsupported", "model %q cannot use tools", def.Model)
		}
	}
	l, most := r.Limits, m.o.Limits
	if l.MaxTokens < 1 || l.MaxRuntimeSec < 1 || l.MaxToolCalls < 0 {
		return no("invalid_request", "max_tokens and max_runtime_sec start at 1, max_tool_calls at 0")
	}
	if l.MaxTokens > most.MaxTokens || l.MaxRuntimeSec > most.MaxRuntimeSec || l.MaxToolCalls > most.MaxToolCalls {
		return no("limit_too_high", "at most %d tokens, %d s and %d tool calls", most.MaxTokens, most.MaxRuntimeSec, most.MaxToolCalls)
	}
	if c := l.MaxCostEUR; c != nil {
		if *c < 0 || math.IsNaN(*c) || math.IsInf(*c, 0) {
			return no("invalid_request", "max_cost_eur is negative")
		}
		if entry.Price == nil || !caps.OutputLimit {
			return no("cost_limit_unsupported", "a cost limit cannot be guaranteed on model %q (no price, or no way to cap its output)", def.Model)
		}
	}
	return def, contract, nil
}

// enqueue makes a job available to the workers, now or at its retry time.
func (m *Manager) enqueue(j *Job) {
	id := j.ID
	if wait := time.Until(j.RetryAt); wait > 0 {
		time.AfterFunc(wait, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.ready = append(m.ready, id)
			m.wake.Signal()
		})
		return
	}
	m.ready = append(m.ready, id)
	m.wake.Signal()
}

func (m *Manager) work() {
	defer m.wg.Done()
	for {
		m.mu.Lock()
		for len(m.ready) == 0 && !m.closing {
			m.wake.Wait()
		}
		if m.closing {
			m.mu.Unlock()
			return
		}
		j := m.jobs[m.ready[0]]
		m.ready = m.ready[1:]
		m.attempt(j) // unlocks
	}
}

// attempt runs j once. It is called with mu held and releases it.
func (m *Manager) attempt(j *Job) {
	defer m.mu.Unlock()
	fatal := func(err error) {
		// The log cannot be written: nothing more may happen on this job. It
		// is taken up again when the runtime restarts.
		if err != nil {
			m.o.Log.Error("job log not written, job left as is until restart", "job_id", j.ID, "err", err)
		}
	}
	if j.State != Queued && j.State != Retrying {
		return // cancelled while it waited
	}
	if time.Since(j.CreatedAt) > m.o.TTL {
		fatal(m.record(j, JobExpired, nil))
		return
	}
	fail := func(code, msg string) { fatal(m.record(j, JobFailed, Problem{code, msg})) }
	entry := m.o.Models[j.Agent.Model]
	if entry.Model == nil {
		fail("unknown_model", fmt.Sprintf("model %q is not configured any more", j.Agent.Model))
		return
	}
	task, err := j.task()
	if err != nil {
		fail("invalid_contract", err.Error())
		return
	}
	left := time.Duration(j.Request.Limits.MaxRuntimeSec)*time.Second - j.Active()
	if left <= 0 {
		fail(agent.BudgetRuntime, fmt.Sprintf("%d s allowed", j.Request.Limits.MaxRuntimeSec))
		return
	}
	if err := m.record(j, AttemptStarted, attemptData{N: j.Attempts + 1}); err != nil {
		fatal(err)
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), left)
	defer stop()
	m.stops[j.ID] = stop
	log := slices.Clone(j.steps)

	m.mu.Unlock()
	var out json.RawMessage
	var broken error // the log failed: whatever the loop says, stop there
	func() {
		defer func() {
			if p := recover(); p != nil {
				m.o.Log.Error("agent loop crashed", "job_id", j.ID, "panic", p)
				err = &agent.Failure{Code: "internal", Msg: "the runtime failed on this job"}
			}
		}()
		env := agent.Env{Model: entry.Model, Price: entry.Price, Tools: m.o.Tools}
		out, err = agent.Run(ctx, env, task, log, func(s agent.Step) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			broken = m.record(j, s.Type, s.Data)
			return broken
		})
	}()
	m.mu.Lock()

	delete(m.stops, j.ID)
	var f *agent.Failure
	var me *model.Error
	switch {
	case broken != nil:
		fatal(broken)
	case err == nil:
		fatal(m.record(j, JobSucceeded, outputData{out}))
	case j.State == CancelRequested:
		fatal(m.record(j, JobCancelled, nil))
	case errors.As(err, &f):
		fail(f.Code, f.Msg)
	case errors.Is(err, context.DeadlineExceeded):
		fail(agent.BudgetRuntime, fmt.Sprintf("%d s allowed", j.Request.Limits.MaxRuntimeSec))
	case errors.Is(err, context.Canceled) && m.closing:
		fatal(m.record(j, AttemptInterrupted, attemptData{}))
	case errors.As(err, &me) && me.Transient && j.Attempts < m.o.Attempts:
		wait := m.o.Backoff << (j.Attempts - 1)
		wait += time.Duration(mrand.Int64N(int64(wait)/2 + 1)) // so that jobs do not all come back at once
		at := time.Now().Add(max(wait, me.RetryAfter)).UTC()
		if err := m.record(j, AttemptFailed, attemptData{Code: "model_error", Message: me.Msg, RetryAt: &at}); err != nil {
			fatal(err)
			return
		}
		m.enqueue(j)
	case errors.As(err, &me):
		fail("model_error", me.Msg)
	default:
		fail("internal", err.Error())
	}
}

// Get returns a job.
func (m *Manager) Get(id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return Job{}, ErrNotFound
	}
	c := *j
	if !c.State.Terminal() {
		c.Usage = agent.Sum(c.steps)
	}
	return c, nil
}

// List returns every job, latest first.
func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.After(out[b].CreatedAt) })
	return out
}

// Events returns a job's log after seq.
func (m *Manager) Events(id string, after int) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[id] == nil {
		return nil, ErrNotFound
	}
	es, err := m.store.read(id, false)
	if err != nil {
		return nil, err
	}
	return es[min(max(after, 0), len(es)):], nil
}

// Cancel asks a job to stop. It can still end otherwise if its answer was
// coming in; asking again changes nothing.
func (m *Manager) Cancel(id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return Job{}, ErrNotFound
	}
	if !j.State.Terminal() && j.State != CancelRequested {
		if err := m.record(j, CancelAsked, nil); err != nil {
			return Job{}, err
		}
		if stop := m.stops[id]; stop != nil {
			stop()
		} else if err := m.record(j, JobCancelled, nil); err != nil {
			return Job{}, err
		}
	}
	return *j, nil
}

// Close stops the running jobs where they are; the next Open takes them up.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return
	}
	m.closing = true
	for _, stop := range m.stops {
		stop()
	}
	m.wake.Broadcast()
	m.mu.Unlock()
	m.wg.Wait()
	m.store.close()
}
