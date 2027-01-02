// Package catalogue is how audit-receiver holds its action table to the project's AuditCatalogue (record 0052, "The list of actions"):
// it reads the document through audit's configuration loader, compares it with the table, and says whether the two agreed. The receiver
// is not ready until they did once, so that no copy takes calls for an action that the writer would judge otherwise. It says nothing but
// fixed words and the names of the table's own actions: no byte of the document goes into an answer or a log line.
package catalogue

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"slices"

	"github.com/truvity/audit/emitter"

	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
)

// The reasons of a difference between the table and the catalogue.
const (
	// ReasonAction: the catalogue lacks an action of the table.
	ReasonAction = "action"
	// ReasonSchema: the schema of an action is not the table's.
	ReasonSchema = "schema"
	// ReasonMeters: an action's set of meter names is not the table's.
	ReasonMeters = "meters"
	// ReasonDefs: defs.schema.json is not the table's.
	ReasonDefs = "defs"
)

// A Difference is one thing in which the catalogue disagrees with the table. Action is a name of the table, and empty for ReasonDefs.
type Difference struct{ Action, Reason string }

// Table is what of the action table the catalogue must hold too: each action with its schema and meter names, and the definitions.
type Table struct {
	actions []string // sorted
	schemas map[string]any
	meters  map[string][]string // sorted
	defs    any
}

// schemaFile is the name of the schema document of an action.
func schemaFile(action string) string { return action + ".schema.json" }

// NewTable takes the table and the bytes of the file it was parsed from, which hold the schema texts that the table does not show. Both
// are of one read of the file.
func NewTable(t *emitter.Table, file []byte) (Table, error) {
	bad := errors.New("the schemas of the action table cannot be read")
	var doc struct {
		Schemas map[string]json.RawMessage `json:"schemas"`
	}
	if err := json.Unmarshal(file, &doc); err != nil {
		return Table{}, bad
	}
	out := Table{actions: t.Names(), schemas: map[string]any{}, meters: map[string][]string{}}
	var ok bool
	if out.defs, ok = jsonValue(doc.Schemas[emitter.DefsName]); !ok {
		return Table{}, bad
	}
	for _, a := range out.actions {
		row, _ := t.Row(a)
		if out.schemas[a], ok = jsonValue(doc.Schemas[schemaFile(a)]); !ok {
			return Table{}, bad
		}
		for _, m := range row.Meters {
			// A retired meter counts: it stays in the table and in the catalogue.
			out.meters[a] = append(out.meters[a], m.Name)
		}
		slices.Sort(out.meters[a])
	}
	return out, nil
}

// Compare says in what the catalogue disagrees with the table, in the order of the actions; none means they agree. The catalogue may
// hold more than the table: during an update it is changed first.
func (t Table) Compare(c *configv1alpha1.AuditCatalogue) []Difference {
	actions := map[string]bool{}
	for _, a := range c.GetActions() {
		actions[a] = true
	}
	schemas := map[string]string{}
	for _, s := range c.GetSchemas() {
		schemas[s.GetName()] = s.GetJson()
	}
	meters := map[string][]string{}
	for _, am := range c.GetActionMeters() {
		meters[am.GetAction()] = slices.Sorted(slices.Values(am.GetMeters()))
	}
	var out []Difference
	if !sameSchema(t.defs, schemas[emitter.DefsName]) {
		out = append(out, Difference{Reason: ReasonDefs})
	}
	for _, a := range t.actions {
		if !actions[a] {
			out = append(out, Difference{a, ReasonAction})
			continue
		}
		if !sameSchema(t.schemas[a], schemas[schemaFile(a)]) {
			out = append(out, Difference{a, ReasonSchema})
		}
		if !slices.Equal(t.meters[a], meters[a]) {
			out = append(out, Difference{a, ReasonMeters})
		}
	}
	return out
}

// sameSchema compares a schema of the table with the text of the catalogue's as JSON values, so that the order of members and the
// spaces make no difference.
func sameSchema(want any, text string) bool {
	got, ok := jsonValue([]byte(text))
	return ok && sameValue(want, got)
}

// jsonValue reads one JSON value, its numbers kept as written.
func jsonValue(data []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	_, err := dec.Token()
	return v, errors.Is(err, io.EOF)
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, there := y[k]
			if !there || !sameValue(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, sameValue)
	case json.Number:
		y, ok := b.(json.Number)
		return ok && sameNumber(x, y)
	default: // a string, a bool or null
		return a == b
	}
}

// sameNumber compares two numbers by value, so that 1, 1.0 and 1e0 are one.
func sameNumber(a, b json.Number) bool {
	if a == b {
		return true
	}
	x, _, errX := big.ParseFloat(a.String(), 10, 256, big.ToNearestEven)
	y, _, errY := big.ParseFloat(b.String(), 10, 256, big.ToNearestEven)
	return errX == nil && errY == nil && x.Cmp(y) == 0
}
