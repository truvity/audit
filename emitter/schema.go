package emitter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// The schemas are JSON Schema 2020-12 documents that a product's generator makes from its action table, and
// github.com/santhosh-tekuri/jsonschema/v6 applies them: the emitter writes no code of its own for a published standard
// when a vetted library exists. The Rust crate of this directory applies the same documents with the `jsonschema` crate,
// and a product's schema vectors keep the two in step for its table (REQ-AUDIT-101).

// SchemaError says where a record failed its schema: the keyword and the path of the member. It never holds a value.
//
// Path is dotted ("unmapped.example.approver"), not a JSON pointer. It holds only member names that the schema declares under
// `properties`, positions in lists and "*" for the first name it does not declare, where it ends: a name that a schema leaves
// free is data of the record. It is "record" when the path cannot be told, as for a document that is not in the set.
type SchemaError struct{ Keyword, Path string }

// Error names the keyword and the path, never a value.
func (e *SchemaError) Error() string { return "schema: " + e.Keyword + " at " + e.Path }

// newCompiler is the compiler for the documents of a catalogue. Nothing is loaded from outside: a $ref to a file or a URL
// must not read anything, and the documents are added by name.
func newCompiler() *jsonschema.Compiler {
	c := jsonschema.NewCompiler()
	c.UseLoader(denyLoader{})
	return c
}

// denyLoader refuses every address the library does not already hold: the documents of a catalogue are added by name, and a
// reference to a file or a URL (file:///etc/hostname was read blind through the default loader, MEASURED 2026-11-07) fails.
type denyLoader struct{}

func (denyLoader) Load(url string) (any, error) {
	return nil, errors.New("schema: " + url + " is not a document of the catalogue")
}

// A Schemas is a set of compiled schema documents by file name; "defs.schema.json" holds the shared definitions.
type Schemas struct {
	compiled map[string]*jsonschema.Schema
	// declared is the same documents, for the path of a refusal.
	declared declared
}

// DefsName is the name of the document of shared definitions.
const DefsName = "defs.schema.json"

// schemaBase is the base of the documents' addresses. Nothing is fetched from it: the documents are added by name, and
// a $ref between them ("defs.schema.json#/$defs/word") resolves against it. The top-level domain .invalid never resolves
// (RFC 2606).
const schemaBase = "https://catalogue.audit.invalid/schema/"

// ParseSchemas compiles the documents (file name to JSON text).
func ParseSchemas(files map[string]string) (*Schemas, error) {
	if _, ok := files[DefsName]; !ok {
		return nil, errors.New("schema: no " + DefsName)
	}
	// The documents are held to what the generator makes before the library sees them (policy.go).
	if err := CheckPolicy(files); err != nil {
		return nil, err
	}
	c := newCompiler()
	for name, text := range files {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
		if err := c.AddResource(schemaBase+name, doc); err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
	}
	s := &Schemas{compiled: map[string]*jsonschema.Schema{}, declared: declaredOf(files)}
	for name := range files {
		sch, err := c.Compile(schemaBase + name)
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
		s.compiled[name] = sch
	}
	return s, nil
}

// Validate checks a record (RFC 8785 bytes) against the document of the given name. The members of the product object
// that are not the product's own are checked here and set aside before the document sees the record, so that no document
// need name them: the original_id of a repair (record 0050), the caller_lost of a caller (record 0052) and the emitter's
// lost (record 0005).
func (s *Schemas) Validate(name string, record []byte) error {
	sch, ok := s.compiled[name]
	if !ok {
		return &SchemaError{"unknown-schema", recordPath}
	}
	// read gives the record without original_id and caller_lost.
	read := func() (any, error) {
		inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(record))
		if err != nil {
			return nil, &SchemaError{"json", recordPath}
		}
		if err := setAsideOriginalID(inst); err != nil {
			return nil, err
		}
		return inst, setAsideCallerLost(inst)
	}
	inst, err := read()
	if err != nil {
		return err
	}
	lost, err := setAsideLost(inst)
	if err != nil {
		return err
	}
	err = sch.Validate(inst)
	// A document may itself declare lost, and require it or make a rule depend on it. Such a document is given the record
	// with lost, as it was before lost was set aside, so that what it accepted it still accepts.
	if err != nil && lost {
		if whole, readErr := read(); readErr == nil && sch.Validate(whole) == nil {
			return nil
		}
	}
	if err != nil {
		var ve *jsonschema.ValidationError
		if errors.As(err, &ve) {
			// The first cause of the first cause, down to the failure itself, but not into an anyOf: which branch a record meant
			// cannot be told, and the Rust crate's library stops there too.
			for len(ve.Causes) > 0 {
				if _, ok := ve.ErrorKind.(*kind.AnyOf); ok {
					break
				}
				ve = ve.Causes[0]
			}
			kw := ""
			if ve.ErrorKind != nil {
				kw = strings.Join(ve.ErrorKind.KeywordPath(), "/")
			}
			return &SchemaError{kw, s.declared.path(name, inst, ve.InstanceLocation)}
		}
		return &SchemaError{"schema", recordPath}
	}
	return nil
}

var errNotJSON = errors.New("not a JSON value of the record profile")

// ParseJSON reads one JSON value into nil, bool, string, int64, []any and map[string]any. It refuses a duplicate
// key, a number that is not an integer of 64 bits, and trailing data: what a record of the canonical form holds.
func ParseJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := readValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errNotJSON
	}
	return v, nil
}

func readValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth+2 {
		return nil, errNotJSON
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case nil, bool, string:
		return t, nil
	case json.Number:
		n, err := strconv.ParseInt(t.String(), 10, 64)
		if err != nil {
			return nil, errNotJSON
		}
		return n, nil
	case json.Delim:
		if t == '{' {
			m := map[string]any{}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := k.(string)
				if !ok {
					return nil, errNotJSON
				}
				if _, dup := m[key]; dup {
					return nil, errNotJSON
				}
				if m[key], err = readValue(dec, depth+1); err != nil {
					return nil, err
				}
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return m, nil
		}
		a := []any{}
		for dec.More() {
			e, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, e)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return a, nil
	}
	return nil, errNotJSON
}
