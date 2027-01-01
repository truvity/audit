package emitter

import (
	"fmt"
	"maps"
	"slices"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// An Activity is one OCSF activity that an action may have; Name is activity_name, empty when the record carries none.
type Activity struct {
	ID   int
	Name string
}

// A Row is one action of a table: the class and the activities it may have, and the outcomes it may report.
type Row struct {
	Name       string // metadata.event_code
	Component  string // the component that writes it
	Class      int
	Activities []Activity
	Outcomes   []Status
	// Meters are the meters the action may carry (record 0007); none for an action that is not metered. A meter named by
	// several rows is declared alike in each.
	Meters []Meter
}

// A Table is the action table of one product's release with the schemas generated from it (record 0004, "The action
// table, the catalogue and validation"). The emitter holds no table of its own: a product generates its rows and schema
// documents and passes them to NewTable. The emitter refuses an action that is not a row (REQ-AUDIT-022) and a record that does not validate
// against the schema of its row (REQ-AUDIT-099). A table is immutable and safe for concurrent use.
type Table struct {
	rows    map[string]Row
	schemas *Schemas
	// declared is the same documents, for the path of a refusal.
	declared Declared
}

// schemaFile is the name of the schema document of an action.
func schemaFile(action string) string { return action + ".schema.json" }

// NewTable returns a table from rows and the schema documents (file name to JSON text), which must hold DefsName and
// the schema of every row. The name of every row must be one a catalogue can hold: two or more lower-case words joined
// by dots, with a hyphen only inside a word. The error of another name gives the number of the row, from 0, not the name.
func NewTable(rows []Row, schemas map[string]string) (*Table, error) {
	for i, r := range rows {
		if !actionNameRE.MatchString(r.Name) {
			return nil, fmt.Errorf("audit table: the action name of row %d must be two or more lower-case words joined by dots, "+
				"with a hyphen only inside a word", i)
		}
	}
	s, err := ParseSchemas(schemas)
	if err != nil {
		return nil, err
	}
	t := &Table{rows: map[string]Row{}, schemas: s, declared: DeclaredOf(schemas)}
	meters := map[string]Meter{}
	for _, r := range rows {
		if err := checkMeters(r.Name, r.Meters); err != nil {
			return nil, err
		}
		for _, m := range r.Meters {
			if prev, ok := meters[m.Name]; ok && !sameMeter(prev, m) {
				return nil, fmt.Errorf("audit table: the meter %q is declared differently by two actions", m.Name)
			}
			meters[m.Name] = m
		}
		if _, dup := t.rows[r.Name]; dup {
			return nil, fmt.Errorf("audit table: the action %q is twice in the table", r.Name)
		}
		if _, ok := s.compiled[schemaFile(r.Name)]; !ok {
			return nil, fmt.Errorf("audit table: the action %q has no schema", r.Name)
		}
		t.rows[r.Name] = r
	}
	return t, nil
}

// Row returns the row of the action.
func (t *Table) Row(name string) (Row, bool) {
	r, ok := t.rows[name]
	return r, ok
}

// Action returns the action of the row with its first activity, the one an action that has only one uses. An action
// whose activity depends on the call (entry's routes follow the method) picks the activity from Row.Activities.
func (t *Table) Action(name string) (Action, bool) {
	r, ok := t.rows[name]
	if !ok || len(r.Activities) == 0 {
		return Action{}, false
	}
	return Action{Name: r.Name, ClassUID: r.Class, ActivityID: r.Activities[0].ID, ActivityName: r.Activities[0].Name}, true
}

// Names returns the actions of the table in order.
func (t *Table) Names() []string { return slices.Sorted(maps.Keys(t.rows)) }

// CheckAction refuses an action that is not a row, or whose class, activity or activity name is not one the row
// has: an unknown action has no schema to hold its records to.
func (t *Table) CheckAction(a Action) error {
	r, ok := t.rows[a.Name]
	if !ok || r.Class != a.ClassUID {
		return refusal.New(connect.CodeInvalidArgument, "schema", "action")
	}
	for _, act := range r.Activities {
		if act.ID == a.ActivityID && act.Name == a.ActivityName {
			return nil
		}
	}
	return refusal.New(connect.CodeInvalidArgument, "schema", "action.activity")
}

// Validate checks a record (RFC 8785 bytes) against the schema of the action it names in metadata.event_code. The
// error names the path of the member, never a value. The path holds only member names that the schema declares, positions in
// lists and "*" for the first name it does not declare; it is "record" when it cannot be told (Declared.Path).
func (t *Table) Validate(record []byte) error {
	// The profile of a record first: no duplicate key, no float, no integer beyond 64 bits.
	v, err := ParseJSON(record)
	if err != nil {
		return refusal.New(connect.CodeInvalidArgument, "schema", "record")
	}
	root, _ := v.(map[string]any)
	md, _ := root["metadata"].(map[string]any)
	name, _ := md["event_code"].(string)
	if _, ok := t.rows[name]; !ok {
		return refusal.New(connect.CodeInvalidArgument, "schema", "metadata.event_code")
	}
	if err := t.schemas.Validate(schemaFile(name), record); err != nil {
		return refusal.New(connect.CodeInvalidArgument, "schema", t.declared.Path(schemaFile(name), v, err))
	}
	return nil
}
