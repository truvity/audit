package emitter

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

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
