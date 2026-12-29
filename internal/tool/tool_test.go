package tool

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func call(t *testing.T, name, args string, env Env) (map[string]any, error) {
	t.Helper()
	tl := Builtin()[name]
	if err := tl.Check(args); err != nil {
		return nil, err
	}
	s, err := tl.Run(context.Background(), env, json.RawMessage(args))
	var out map[string]any
	if err == nil {
		err = json.Unmarshal([]byte(s), &out)
	}
	return out, err
}

func TestStats(t *testing.T) {
	out, err := call(t, "stats_describe", `{"groups":[{"name":"a","values":[1,2,3,4]},{"name":"b","values":[3,4,5,6]},{"name":"c","values":[7]}]}`, Env{})
	if err != nil {
		t.Fatal(err)
	}
	g := out["groups"].([]any)
	a, b, c := g[0].(map[string]any), g[1].(map[string]any), g[2].(map[string]any)
	near := func(got any, want float64) bool { return math.Abs(got.(float64)-want) < 1e-9 }
	// sd = sqrt(5/3); Welch's t = 2 / sqrt(2·(5/3)/4)
	if !near(a["mean"], 2.5) || !near(a["median"], 2.5) || !near(a["sd"], math.Sqrt(5.0/3)) || !near(b["welch_t"], 2/math.Sqrt(5.0/6)) {
		t.Fatalf("%v %v", a, b)
	}
	if c["sd"] != nil || c["welch_t"] != nil {
		t.Fatalf("one value has no deviation: %v", c)
	}
	if _, err := call(t, "stats_describe", `{"groups":[{"name":"a","values":["1"]}]}`, Env{}); err == nil {
		t.Fatal("a string is not a number")
	}
}

func TestContextReadInParts(t *testing.T) {
	text := `"` + strings.Repeat("é", ReadChunk+10) + `"`
	env := Env{Context: []Item{{ID: "x", Content: json.RawMessage(text)}}}
	one, err := call(t, "context_read", `{"id":"x"}`, env)
	if err != nil || one["next_offset"].(float64) != ReadChunk {
		t.Fatal(one["next_offset"], err)
	}
	two, err := call(t, "context_read", `{"id":"x","offset":8192}`, env)
	if err != nil || two["next_offset"] != nil || one["content"].(string)+two["content"].(string) != text {
		t.Fatal("parts do not add up", err)
	}
	if _, err := call(t, "context_read", `{"id":"other"}`, env); err == nil {
		t.Fatal("unknown item")
	}
}
