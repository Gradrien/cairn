// Package agent runs one agent on one task: the loop, its budgets, and the
// check of what it hands back. It keeps nothing: every step goes to a log it
// is given, and it starts again from that log.
package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"cairn/internal/schema"
)

// Definition is a reusable agent: who it is, the model it runs on, and the
// tools it may ever be granted. A job copies the one it starts with, so
// editing the file never changes a job under way.
type Definition struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Model        string   `json:"model"` // a model of the runtime's config
	Tools        []string `json:"tools,omitempty"`
	MaxOutput    int64    `json:"max_output_tokens"`
	Instructions string   `json:"instructions"`
}

const defaultMaxOutput = 4096

// Name is what names and ids look like everywhere in the runtime.
var Name = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

// ParseDefinition reads agents/<name>.md: "key: value" front matter, then the
// instructions.
func ParseDefinition(name, text string) (Definition, error) {
	d := Definition{Name: name, MaxOutput: defaultMaxOutput}
	if !Name.MatchString(name) {
		return d, fmt.Errorf("agent name %q", name)
	}
	rest, ok := strings.CutPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "---\n")
	front, body, ok2 := strings.Cut(rest, "\n---\n")
	if !ok || !ok2 {
		return d, fmt.Errorf("agent %s: no front matter", name)
	}
	for _, l := range strings.Split(front, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if strings.TrimSpace(l) == "" {
			continue
		}
		v = strings.TrimSpace(v)
		switch k = strings.TrimSpace(k); {
		case !ok:
			return d, fmt.Errorf("agent %s: %q is not \"key: value\"", name, l)
		case k == "description":
			d.Description = v
		case k == "model":
			d.Model = v
		case k == "tools":
			for _, t := range strings.Split(v, ",") {
				if t = strings.TrimSpace(t); t != "" {
					d.Tools = append(d.Tools, t)
				}
			}
		case k == "max_output_tokens":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 {
				return d, fmt.Errorf("agent %s: max_output_tokens %q", name, v)
			}
			d.MaxOutput = n
		default:
			// A misspelt "tools" must not silently change what an agent may do.
			return d, fmt.Errorf("agent %s: unknown key %q", name, k)
		}
	}
	if d.Model == "" {
		return d, fmt.Errorf("agent %s: no model", name)
	}
	if d.Instructions = strings.TrimSpace(body); d.Instructions == "" {
		return d, fmt.Errorf("agent %s: no instructions", name)
	}
	return d, nil
}

// Contract is the shape of the answer a client expects, by name: a JSON
// Schema, and the verifiers to run on top of it. Cairn knows nothing of what
// the fields mean.
type Contract struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	// Verify names extra checks; see verifiers.
	Verify   []string `json:"verify,omitempty"`
	compiled *jsonschema.Schema
}

// Compile readies the contract; it must be called before Check.
func (c *Contract) Compile() error {
	s, err := schema.Compile(c.Schema)
	if err != nil {
		return fmt.Errorf("contract %s: %w", c.Name, err)
	}
	for _, v := range c.Verify {
		if verifiers[v] == nil {
			return fmt.Errorf("contract %s: unknown verifier %q", c.Name, v)
		}
	}
	c.compiled = s
	return nil
}
