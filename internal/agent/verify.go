package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cairn/internal/schema"
)

// verifiers check what a schema cannot. evidence is everything the agent was
// shown: its context, by id and content, and what its tools answered.
var verifiers = map[string]func(output any, evidence []string) []string{
	"sources_grounded": sourcesGrounded,
}

// sourcesGrounded: every object under a "sources" key that carries a "ref"
// must cite something the agent was really shown: the id of a context item,
// or a string found in the context or in a tool's answer. It catches invented
// references; it does not say the source supports the claim.
func sourcesGrounded(output any, evidence []string) []string {
	var bad []string
	seen := func(ref string) bool {
		for _, e := range evidence {
			if strings.Contains(e, ref) {
				return true
			}
		}
		return false
	}
	var walk func(v any, path string, source bool)
	walk = func(v any, path string, source bool) {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["ref"].(string); ok && source {
				if q := strings.TrimSpace(ref); len(q) < 3 || !seen(q) {
					bad = append(bad, fmt.Sprintf("%s/ref: %q is not in the context you were given nor in a tool's answer", path, ref))
				}
			}
			for k, x := range v {
				walk(x, path+"/"+k, k == "sources")
			}
		case []any:
			for i, x := range v {
				walk(x, fmt.Sprintf("%s/%d", path, i), source)
			}
		}
	}
	walk(output, "", false)
	return bad
}

// check returns the answer as JSON, or what is wrong with it, in words the
// model can act on.
func (t *Task) check(text string, evidence []string) (json.RawMessage, error) {
	from, to := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if from < 0 || to < from {
		return nil, errors.New("the answer holds no JSON object")
	}
	// Models like to wrap JSON in a code fence or a sentence.
	raw := []byte(text[from : to+1])
	if err := schema.Validate(t.Contract.compiled, raw); err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	var bad []string
	for _, name := range t.Contract.Verify {
		bad = append(bad, verifiers[name](v, evidence)...)
	}
	if len(bad) > 0 {
		return nil, errors.New(strings.Join(bad, "\n"))
	}
	return raw, nil
}
