// Package schema checks JSON documents against JSON Schema (2020-12).
package schema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// noLoad: a schema never makes cairn read a file or a URL.
type noLoad struct{}

func (noLoad) Load(url string) (any, error) {
	return nil, fmt.Errorf("external reference %s: not allowed", url)
}

func Compile(raw []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.UseLoader(noLoad{})
	if err := c.AddResource("cairn:schema", doc); err != nil {
		return nil, err
	}
	return c.Compile("cairn:schema")
}

// Validate says, one per line, where doc strays from s.
func Validate(s *jsonschema.Schema, doc []byte) error {
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return fmt.Errorf("not valid JSON: %w", err)
	}
	err = s.Validate(v)
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err
	}
	var lines []string
	leaves(ve, &lines)
	if len(lines) > 12 {
		lines = append(lines[:12], fmt.Sprintf("… and %d more", len(lines)-12))
	}
	return errors.New(strings.Join(lines, "\n"))
}

var printer = message.NewPrinter(language.English)

func leaves(e *jsonschema.ValidationError, out *[]string) {
	if len(e.Causes) == 0 {
		*out = append(*out, "/"+strings.Join(e.InstanceLocation, "/")+": "+e.ErrorKind.LocalizedString(printer))
	}
	for _, c := range e.Causes {
		leaves(c, out)
	}
}

// Canonical rewrites a JSON document with sorted keys and no spaces, so that
// equal documents have equal bytes.
func Canonical(raw []byte) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}
