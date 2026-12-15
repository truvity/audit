package emitterblock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/truvity/audit/emitter"
)

// TableFileVersion is the version of the file form of an action table. A file with another version is refused.
const TableFileVersion = 1

// tableFileMax is the largest table file the loader reads, in bytes: a table and its schema documents are kilobytes.
const tableFileMax = 8 << 20

// The file form of an action table (docs/reference/emitter-block.md, "The action table as a file") holds what emitter.NewTable takes:
// the rows, and the schema documents by file name. The words are the table's own: an outcome is "success" or "failure", a meter's kind
// is "count" or "gauge".
type tableFile struct {
	Version int                        `json:"version"`
	Rows    []rowFile                  `json:"rows"`
	Schemas map[string]json.RawMessage `json:"schemas"`
}

type rowFile struct {
	Name       string         `json:"name"`
	Component  string         `json:"component"`
	Class      int            `json:"class"`
	Activities []activityFile `json:"activities"`
	Outcomes   []string       `json:"outcomes"`
	Meters     []meterFile    `json:"meters,omitempty"`
}

type activityFile struct {
	ID   int    `json:"id"`
	Name string `json:"name,omitempty"`
}

type meterFile struct {
	Name     string   `json:"name"`
	Unit     string   `json:"unit"`
	Kind     string   `json:"kind"`
	Combine  string   `json:"combine,omitempty"`
	Outcomes []string `json:"outcomes,omitempty"`
	Retired  bool     `json:"retired,omitempty"`
}

// LoadTable reads the action table in the file at path (ParseTable). A sidecar calls it once, at its start, and a table that does not
// load stops the start: a process that served another table than the one it was given is worse than one that does not start.
func LoadTable(path string) (*emitter.Table, error) {
	f, err := os.Open(path) //nolint:gosec // the path is the host's own configuration
	if err != nil {
		return nil, fmt.Errorf("emitterblock: the table file: %w", err)
	}
	defer func() { _ = f.Close() }()
	return ParseTable(f)
}

// ParseTable reads the file form of an action table and returns emitter.NewTable of it. The document is read strictly: an unknown
// member, a key that is twice in one object, a version other than TableFileVersion, an outcome that is not success or failure, and
// anything after the document are refused. What the table itself refuses (a row with no schema, a meter declared two ways, a schema
// that breaks the policy) is NewTable's, and its error is returned. No error holds a value of the document but the name of the member.
func ParseTable(r io.Reader) (*emitter.Table, error) {
	data, err := io.ReadAll(io.LimitReader(r, tableFileMax+1))
	if err != nil {
		return nil, fmt.Errorf("emitterblock: the table file: %w", err)
	}
	if len(data) > tableFileMax {
		return nil, fmt.Errorf("emitterblock: the table file is larger than %d bytes", tableFileMax)
	}
	if err := noDuplicateKeys(data); err != nil {
		return nil, err
	}
	var f tableFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("emitterblock: the table file does not parse: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("emitterblock: the table file has data after the document")
	}
	if f.Version != TableFileVersion {
		return nil, fmt.Errorf("emitterblock: the table file has version %d, want %d", f.Version, TableFileVersion)
	}
	rows := make([]emitter.Row, 0, len(f.Rows))
	for _, rf := range f.Rows {
		outcomes, err := statusesOf(rf.Outcomes)
		if err != nil {
			return nil, fmt.Errorf("emitterblock: the row %q: %w", rf.Name, err)
		}
		row := emitter.Row{Name: rf.Name, Component: rf.Component, Class: rf.Class, Outcomes: outcomes}
		for _, a := range rf.Activities {
			row.Activities = append(row.Activities, emitter.Activity{ID: a.ID, Name: a.Name})
		}
		for _, m := range rf.Meters {
			mo, err := statusesOf(m.Outcomes)
			if err != nil {
				return nil, fmt.Errorf("emitterblock: the meter %q of the row %q: %w", m.Name, rf.Name, err)
			}
			row.Meters = append(row.Meters, emitter.Meter{
				Name: m.Name, Unit: m.Unit, Kind: emitter.MeterKind(m.Kind), Combine: m.Combine, Outcomes: mo, Retired: m.Retired,
			})
		}
		rows = append(rows, row)
	}
	schemas := make(map[string]string, len(f.Schemas))
	for name, doc := range f.Schemas {
		schemas[name] = string(doc)
	}
	return emitter.NewTable(rows, schemas)
}

// statusesOf maps the words of the file to the outcomes; none stays none (a meter then records success alone).
func statusesOf(words []string) ([]emitter.Status, error) {
	var out []emitter.Status
	for _, w := range words {
		switch w {
		case "success":
			out = append(out, emitter.StatusSuccess)
		case "failure":
			out = append(out, emitter.StatusFailure)
		default:
			return nil, errors.New("an outcome is success or failure")
		}
	}
	return out, nil
}

// noDuplicateKeys refuses a JSON document in which a key is twice in one object, at any depth: Go's decoder would keep the last
// silently, and a table whose two readings differ is a table that nobody reviewed. It walks the tokens with a stack and no recursion.
func noDuplicateKeys(data []byte) error {
	type frame struct {
		keys      map[string]bool // nil for an array
		expectKey bool
	}
	var stack []frame
	// valueDone says the enclosing object has read one value, so that its next token is a key.
	valueDone := func() {
		if n := len(stack); n > 0 && stack[n-1].keys != nil {
			stack[n-1].expectKey = true
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("emitterblock: the table file does not parse: %w", err)
		}
		if n := len(stack); n > 0 && stack[n-1].keys != nil && stack[n-1].expectKey {
			if d, ok := tok.(json.Delim); ok && d == '}' {
				stack = stack[:n-1]
				valueDone()
				continue
			}
			key, _ := tok.(string)
			if stack[n-1].keys[key] {
				return fmt.Errorf("emitterblock: the table file has the key %q twice in one object", key)
			}
			stack[n-1].keys[key] = true
			stack[n-1].expectKey = false
			continue
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{':
				stack = append(stack, frame{keys: map[string]bool{}, expectKey: true})
			case '[':
				stack = append(stack, frame{})
			case ']':
				stack = stack[:len(stack)-1]
				valueDone()
			}
			continue
		}
		valueDone()
	}
}
