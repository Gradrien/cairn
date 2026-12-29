// Package jobs gives agents' work a life of its own: a job is accepted once,
// written down before anything else happens, run by a bounded number of
// workers, and taken up again where it stopped after a crash.
//
// A job's log is its only truth. What a job is — its state, what it consumed,
// where its agent stood — is computed from its events, never stored apart.
package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"cairn/internal/agent"
	"cairn/internal/schema"
	"cairn/internal/tool"
)

// State of a job. Terminal ones never change.
type State string

const (
	Queued          State = "queued"
	Running         State = "running"
	Retrying        State = "retrying" // waits for its next attempt
	CancelRequested State = "cancel_requested"
	Succeeded       State = "succeeded"
	Failed          State = "failed"
	Cancelled       State = "cancelled"
	Expired         State = "expired"
)

func (s State) Terminal() bool {
	return s == Succeeded || s == Failed || s == Cancelled || s == Expired
}

// Request is what a client asks for.
type Request struct {
	ProtocolVersion string       `json:"protocol_version"`
	RequestID       string       `json:"request_id"`
	CorrelationID   string       `json:"correlation_id"`
	WorkspaceID     string       `json:"workspace_id"`
	Role            string       `json:"role"` // the agent definition to run
	Objective       string       `json:"objective"`
	Context         []tool.Item  `json:"context"`
	Tools           []string     `json:"tools"`
	Limits          agent.Limits `json:"limits"`
	OutputContract  string       `json:"output_contract"`
}

// digest tells two requests apart whatever the order of their keys.
func (r Request) digest() (string, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	if raw, err = schema.Canonical(raw); err != nil {
		return "", err
	}
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:]), nil
}

// The job's own events; the agent's steps (package agent) sit between them.
const (
	Submitted          = "job.submitted"
	AttemptStarted     = "attempt.started"
	AttemptInterrupted = "attempt.interrupted"
	AttemptFailed      = "attempt.failed"
	CancelAsked        = "cancel.requested"
	JobSucceeded       = "job.succeeded"
	JobFailed          = "job.failed"
	JobCancelled       = "job.cancelled"
	JobExpired         = "job.expired"
)

// Event is one line of a job's log. Seq starts at 1 and has no gap.
type Event struct {
	Seq  int             `json:"seq"`
	At   time.Time       `json:"at"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

type submitted struct {
	ID       string           `json:"id"`
	Client   string           `json:"client"`
	Digest   string           `json:"digest"`
	Runtime  string           `json:"runtime"` // the build that accepted it
	Request  Request          `json:"request"`
	Agent    agent.Definition `json:"agent"`
	Contract agent.Contract   `json:"contract"`
}

type attemptData struct {
	N int `json:"n,omitempty"`
	// Crash: the runtime died, against a clean stop. Only crashes use up attempts.
	Crash   bool       `json:"crash,omitempty"`
	Code    string     `json:"code,omitempty"`
	Message string     `json:"message,omitempty"`
	RetryAt *time.Time `json:"retry_at,omitempty"`
}

type outputData struct {
	Output json.RawMessage `json:"output"`
}

// Problem is why a job failed.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Job is a log folded into what one wants to know of it.
type Job struct {
	submitted
	State     State
	Seq       int
	CreatedAt time.Time
	UpdatedAt time.Time
	StartedAt time.Time // zero until the first attempt
	RetryAt   time.Time
	Output    json.RawMessage
	Problem   *Problem
	Usage     agent.Totals
	Attempts  int // those that count against the limit

	inAttempt bool
	attemptAt time.Time
	active    time.Duration // time spent in attempts that ended
	steps     []agent.Step  // dropped once terminal
}

// Active is how long the job has been worked on, as of its last event.
func (j *Job) Active() time.Duration {
	if j.inAttempt {
		return j.active + j.UpdatedAt.Sub(j.attemptAt)
	}
	return j.active
}

func (j *Job) apply(e Event) error {
	if e.Seq != j.Seq+1 {
		return fmt.Errorf("event %d after %d", e.Seq, j.Seq)
	}
	if (e.Seq == 1) != (e.Type == Submitted) {
		return fmt.Errorf("event %d is %s", e.Seq, e.Type)
	}
	if j.State.Terminal() {
		return fmt.Errorf("event %s on a job that is over", e.Type)
	}
	endAttempt := func() {
		if j.inAttempt {
			j.active += e.At.Sub(j.attemptAt)
			j.inAttempt = false
		}
	}
	read := func(v any) error {
		if err := json.Unmarshal(e.Data, v); err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Seq, e.Type, err)
		}
		return nil
	}
	switch {
	case e.Type == Submitted:
		if err := read(&j.submitted); err != nil {
			return err
		}
		j.State, j.CreatedAt = Queued, e.At
	case e.Type == AttemptStarted:
		j.State, j.inAttempt, j.attemptAt = Running, true, e.At
		j.Attempts++
		if j.StartedAt.IsZero() {
			j.StartedAt = e.At
		}
	case e.Type == AttemptInterrupted || e.Type == AttemptFailed:
		var d attemptData
		if err := read(&d); err != nil {
			return err
		}
		if e.Type == AttemptInterrupted && d.Crash {
			// The clock stopped with the last thing the dead runtime wrote.
			j.active += j.UpdatedAt.Sub(j.attemptAt)
			j.inAttempt = false
		}
		if e.Type == AttemptInterrupted && !d.Crash {
			j.Attempts--
		}
		endAttempt()
		if j.State != CancelRequested {
			j.State = Retrying
		}
		j.RetryAt = time.Time{}
		if d.RetryAt != nil {
			j.RetryAt = *d.RetryAt
		}
	case e.Type == CancelAsked:
		j.State = CancelRequested
	case e.Type == JobSucceeded:
		var d outputData
		if err := read(&d); err != nil {
			return err
		}
		endAttempt()
		j.State, j.Output = Succeeded, d.Output
	case e.Type == JobFailed:
		j.Problem = &Problem{}
		if err := read(j.Problem); err != nil {
			return err
		}
		endAttempt()
		j.State = Failed
	case e.Type == JobCancelled:
		endAttempt()
		j.State = Cancelled
	case e.Type == JobExpired:
		j.State = Expired
	case agent.IsStep(e.Type):
		s := agent.Step{Type: e.Type}
		if err := read(&s.Data); err != nil {
			return err
		}
		j.steps = append(j.steps, s)
	default:
		// Written by a newer cairn: guessing what it means could run a job twice.
		return fmt.Errorf("unknown event %s", e.Type)
	}
	j.Seq, j.UpdatedAt = e.Seq, e.At
	if j.State.Terminal() {
		j.Usage, j.steps = agent.Sum(j.steps), nil
	}
	return nil
}

func (j *Job) task() (*agent.Task, error) {
	t := &agent.Task{Agent: j.Agent, Contract: j.Contract, Objective: j.Request.Objective,
		Context: j.Request.Context, Tools: j.Request.Tools, Limits: j.Request.Limits}
	return t, t.Contract.Compile()
}
