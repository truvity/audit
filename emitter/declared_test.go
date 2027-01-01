package emitter

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// A path that the schema documents and the record cannot account for is "record".
func TestAPathThatCannotBeToldIsTheRecord(t *testing.T) {
	record := map[string]any{"a": []any{"x"}, "b": "x"}
	d := declaredOf(map[string]string{"k.schema.json": `{"properties":{"a":{"items":{}},"b":{},"c":{}}}`})
	for name, tc := range map[string]struct {
		d        declared
		doc      string
		segments []string
	}{
		"no documents":                {nil, "k.schema.json", []string{"b"}},
		"no such document":            {d, "other.schema.json", []string{"b"}},
		"no path":                     {d, "k.schema.json", nil},
		"an empty name alone":         {d, "k.schema.json", []string{""}},
		"a member the record lacks":   {d, "k.schema.json", []string{"c"}},
		"a position beyond the list":  {d, "k.schema.json", []string{"a", "1"}},
		"a name where the list is":    {d, "k.schema.json", []string{"a", "x"}},
		"a step below a plain member": {d, "k.schema.json", []string{"b", "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.d.path(tc.doc, record, tc.segments); got != "record" {
				t.Fatalf("path = %q, want record", got)
			}
		})
	}
}

// A program that calls Schemas.Validate itself, without a table, gets the same path: a member name that the schema leaves
// free is in neither the error's text nor its Path.
//
// verifies: REQ-AUDIT-343
func TestSchemasValidateNeverShowsAFreeMemberName(t *testing.T) {
	s, err := ParseSchemas(map[string]string{
		DefsName:        `{"$defs":{}}`,
		"k.schema.json": `{"type":"object","properties":{"labels":{"type":"object","maxProperties":4,"additionalProperties":{"type":"integer"}}}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	const free = "someone@example.org"
	err = s.Validate("k.schema.json", []byte(`{"labels":{"`+free+`":"x"}}`))
	var se *SchemaError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), free) || strings.Contains(se.Path, free) || se.Path != "labels.*" {
		t.Fatalf("path %q, error %q", se.Path, err)
	}
}

// The path of a refusal for a schema holds only names that the schema declares, as the writer and the Rust crate do it.
//
// verifies: REQ-AUDIT-343
func TestThePathOfASchemaRefusalHoldsOnlyDeclaredNames(t *testing.T) {
	b, err := os.ReadFile("vectors/schema-path-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Action string
		Defs   json.RawMessage
		Schema json.RawMessage
		Cases  []struct {
			Name, Path string
			Record     map[string]any
		}
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	table, err := NewTable(
		[]Row{{Name: v.Action, Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Check"}}, Outcomes: []Status{StatusSuccess}}},
		map[string]string{DefsName: string(v.Defs), v.Action + ".schema.json": string(v.Schema)})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			record := maps.Clone(c.Record)
			record["metadata"] = map[string]any{"event_code": v.Action}
			rec, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			err = table.Validate(rec)
			var ce *connect.Error
			if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
				t.Fatalf("err = %v", err)
			}
			reason, _ := refusal.Reason(err)
			if path, _ := refusal.FieldPath(err); reason != "schema" || path != c.Path {
				t.Fatalf("%s at %q, want schema at %q", reason, path, c.Path)
			}
		})
	}
}
