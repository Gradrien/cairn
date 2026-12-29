// Package tool holds the tools an agent of the runtime may call. Each one
// declares its effect, which decides what happens when a crash hides whether
// it ran.
package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"cairn/internal/schema"
)

// Effect is what running a tool twice would do.
type Effect string

const (
	// Read changes nothing: after a crash it simply runs again.
	Read Effect = "read"
	// Write changes something outside the job: after a crash in the middle,
	// cairn does not know whether it happened, and never runs it again by itself.
	Write Effect = "write"
)

// Item is a piece of context the client chose to share with the job.
type Item struct {
	Type           string          `json:"type"`
	ID             string          `json:"id"`
	Version        int             `json:"version"`
	Classification string          `json:"classification"`
	Fields         []string        `json:"fields"`
	Content        json.RawMessage `json:"content"`
}

// Env is all a tool sees of the job.
type Env struct{ Context []Item }

type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
	Effect      Effect
	Run         func(ctx context.Context, env Env, args json.RawMessage) (string, error)
	args        *jsonschema.Schema
}

// Check validates the arguments the model wrote.
func (t *Tool) Check(args string) error {
	if args == "" {
		args = "{}"
	}
	return schema.Validate(t.args, []byte(args))
}

// Registry is the tools this runtime has, by name.
type Registry map[string]*Tool

// Add registers a tool; its schema must compile.
func (r Registry) Add(t Tool) error {
	s, err := schema.Compile(t.Schema)
	if err != nil {
		return fmt.Errorf("tool %s: %w", t.Name, err)
	}
	if t.Effect != Read && t.Effect != Write {
		return fmt.Errorf("tool %s: effect %q", t.Name, t.Effect)
	}
	if r[t.Name] != nil {
		return fmt.Errorf("tool %s: registered twice", t.Name)
	}
	t.args = s
	r[t.Name] = &t
	return nil
}

// Builtin are the tools cairn comes with. None of them reaches the network,
// the disk or a shell.
func Builtin() Registry {
	r := Registry{}
	for _, t := range []Tool{contextRead, statsDescribe} {
		if err := r.Add(t); err != nil {
			panic(err) // a schema written in this file
		}
	}
	return r
}

// ReadChunk is how much context_read returns at once, in bytes.
const ReadChunk = 8 << 10

var contextRead = Tool{
	Name:        "context_read",
	Description: "Read a context item by id. Long items come in parts: pass next_offset to go on.",
	Schema:      json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"offset":{"type":"integer","minimum":0}},"required":["id"],"additionalProperties":false}`),
	Effect:      Read,
	Run: func(_ context.Context, env Env, raw json.RawMessage) (string, error) {
		var a struct {
			ID     string `json:"id"`
			Offset int    `json:"offset"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		for _, it := range env.Context {
			if it.ID != a.ID {
				continue
			}
			text := []rune(string(it.Content))
			if a.Offset > len(text) {
				return "", fmt.Errorf("offset %d is past the end (%d)", a.Offset, len(text))
			}
			end := min(a.Offset+ReadChunk, len(text))
			out := map[string]any{"id": it.ID, "version": it.Version, "content": string(text[a.Offset:end])}
			if end < len(text) {
				out["next_offset"] = end
			}
			b, err := json.Marshal(out)
			return string(b), err
		}
		return "", fmt.Errorf("no context item %q", a.ID)
	},
}

var statsDescribe = Tool{
	Name: "stats_describe",
	Description: "Exact statistics of samples of numbers: n, mean, sample standard deviation, min, median, max. " +
		"With two groups or more, also each group's mean difference from the first and Welch's t. Use it instead of computing by hand.",
	Schema: json.RawMessage(`{"type":"object","properties":{"groups":{"type":"array","minItems":1,"maxItems":20,"items":{"type":"object",
		"properties":{"name":{"type":"string"},"values":{"type":"array","minItems":1,"maxItems":10000,"items":{"type":"number"}}},
		"required":["name","values"],"additionalProperties":false}}},"required":["groups"],"additionalProperties":false}`),
	Effect: Read,
	Run: func(_ context.Context, _ Env, raw json.RawMessage) (string, error) {
		var a struct {
			Groups []struct {
				Name   string    `json:"name"`
				Values []float64 `json:"values"`
			} `json:"groups"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		type row struct {
			Name     string   `json:"name"`
			N        int      `json:"n"`
			Mean     float64  `json:"mean"`
			SD       *float64 `json:"sd"` // null for a single value
			Min      float64  `json:"min"`
			Median   float64  `json:"median"`
			Max      float64  `json:"max"`
			Diff     *float64 `json:"mean_diff_from_first,omitempty"`
			WelchT   *float64 `json:"welch_t,omitempty"`
			variance float64
		}
		var rows []row
		for i, g := range a.Groups {
			v := append([]float64(nil), g.Values...)
			sort.Float64s(v)
			n := len(v)
			r := row{Name: g.Name, N: n, Min: v[0], Max: v[n-1], Median: (v[(n-1)/2] + v[n/2]) / 2}
			for _, x := range v {
				r.Mean += x / float64(n)
			}
			if n > 1 {
				for _, x := range v {
					r.variance += (x - r.Mean) * (x - r.Mean) / float64(n-1)
				}
				sd := math.Sqrt(r.variance)
				r.SD = &sd
			}
			if i > 0 {
				d := r.Mean - rows[0].Mean
				r.Diff = &d
				if se := math.Sqrt(r.variance/float64(n) + rows[0].variance/float64(rows[0].N)); se > 0 && n > 1 && rows[0].N > 1 {
					t := d / se
					r.WelchT = &t
				}
			}
			rows = append(rows, r)
		}
		b, err := json.Marshal(map[string]any{"groups": rows})
		return string(b), err
	},
}
