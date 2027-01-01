package emitterblock_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/emitterblock"
)

const goodSchemas = `"schemas": {"defs.schema.json": {}, "a.one.schema.json": {"type": "object"}}`

// doc is a table file with the rows and the schemas given, in the form of testdata/table.json.
func doc(version, rows, schemas string) string {
	return `{"version": ` + version + `, "rows": ` + rows + `, ` + schemas + `}`
}

const goodRow = `{"name": "a.one", "component": "c", "class": 6003, "activities": [{"id": 99, "name": "A"}], "outcomes": ["success"]}`

func parse(s string) (*emitter.Table, error) { return emitterblock.ParseTable(strings.NewReader(s)) }

func TestLoadTable(t *testing.T) {
	tb, err := emitterblock.LoadTable(filepath.Join("testdata", "table.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := tb.Names(), []string{"kit.call", "kit.metered"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	row, ok := tb.Row("kit.metered")
	if !ok {
		t.Fatal("no row kit.metered")
	}
	want := emitter.Row{
		Name: "kit.metered", Component: "kit", Class: 6003, Activities: []emitter.Activity{{ID: 99, Name: "Meter"}},
		Outcomes: []emitter.Status{emitter.StatusSuccess, emitter.StatusFailure},
		Meters: []emitter.Meter{
			{Name: "kit.requests", Unit: "requests", Kind: emitter.MeterCount},
			{Name: "kit.depth", Unit: "items", Kind: emitter.MeterGauge, Combine: "last", Outcomes: []emitter.Status{emitter.StatusSuccess, emitter.StatusFailure}},
			{Name: "kit.old", Unit: "requests", Kind: emitter.MeterCount, Retired: true},
		},
	}
	if !reflect.DeepEqual(row, want) {
		t.Fatalf("row = %+v\nwant   %+v", row, want)
	}
	if act, ok := tb.Action("kit.call"); !ok || act.ActivityName != "Call" || act.ClassUID != 6003 {
		t.Fatalf("action = %+v, %v", act, ok)
	}
}

func TestLoadTableFileErrors(t *testing.T) {
	if _, err := emitterblock.LoadTable(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("a missing file loaded")
	}
	big := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(big, []byte(`{"version": 1, "pad": "`+strings.Repeat("x", 9<<20)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := emitterblock.LoadTable(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("a table file of 9 MiB: %v", err)
	}
}

func TestParseTable(t *testing.T) {
	if _, err := parse(doc("1", "["+goodRow+"]", goodSchemas)); err != nil {
		t.Fatalf("the good document: %v", err)
	}
	for _, c := range []struct{ name, in, want string }{
		{"another version", doc("2", "["+goodRow+"]", goodSchemas), "version 2"},
		{"no version", `{"rows": [` + goodRow + `], ` + goodSchemas + `}`, "version 0"},
		{"an unknown member", `{"version": 1, "extra": 1, "rows": [], ` + goodSchemas + `}`, "unknown field"},
		{"an unknown member of a row", doc("1", `[{"name": "a.one", "component": "c", "class": 6003, "activities": [{"id": 1}], "outcomes": ["success"], "tenant": "optional"}]`, goodSchemas), "unknown field"},
		{"a key twice", `{"version": 1, "version": 1, "rows": [], ` + goodSchemas + `}`, `the key "version" twice`},
		{"a key twice in a schema", doc("1", "["+goodRow+"]", `"schemas": {"defs.schema.json": {}, "a.one.schema.json": {"type": "object", "properties": {"x": {}, "x": {}}}}`), `the key "x" twice`},
		{"a schema name twice", doc("1", "["+goodRow+"]", `"schemas": {"defs.schema.json": {}, "a.one.schema.json": {}, "a.one.schema.json": {}}`), `the key "a.one.schema.json" twice`},
		{"data after the document", doc("1", "["+goodRow+"]", goodSchemas) + ` {}`, "after the document"},
		{"not JSON", `{"version": 1,`, "does not parse"},
		{"an outcome that is not a word of the table", doc("1", `[{"name": "a.one", "component": "c", "class": 6003, "activities": [{"id": 1}], "outcomes": ["ok"]}]`, goodSchemas), "success or failure"},
		{"a meter outcome that is not a word of the table", doc("1", `[{"name": "a.one", "component": "c", "class": 6003, "activities": [{"id": 1}], "outcomes": ["success"], "meters": [{"name": "a.m", "unit": "u", "kind": "count", "outcomes": ["done"]}]}]`, goodSchemas), "success or failure"},
		{"a row with no schema", doc("1", "["+goodRow+"]", `"schemas": {"defs.schema.json": {}}`), "no schema"},
		{"no shared definitions", doc("1", "["+goodRow+"]", `"schemas": {"a.one.schema.json": {}}`), "defs.schema.json"},
		{"an action twice", doc("1", "["+goodRow+", "+goodRow+"]", goodSchemas), "twice"},
		{"a meter of a kind that does not exist", doc("1", `[{"name": "a.one", "component": "c", "class": 6003, "activities": [{"id": 1}], "outcomes": ["success"], "meters": [{"name": "a.m", "unit": "u", "kind": "histogram"}]}]`, goodSchemas), "count or gauge"},
		{"a count that combines", doc("1", `[{"name": "a.one", "component": "c", "class": 6003, "activities": [{"id": 1}], "outcomes": ["success"], "meters": [{"name": "a.m", "unit": "u", "kind": "count", "combine": "avg"}]}]`, goodSchemas), "no combination"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tb, err := parse(c.in)
			if err == nil {
				t.Fatalf("loaded: %v", tb.Names())
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not say %q", err, c.want)
			}
		})
	}
}

// TestNoDuplicateKeyInAnArray: the same key in two objects of one array is not a duplicate.
func TestNoDuplicateKeyInAnArray(t *testing.T) {
	rows := `[` + goodRow + `, ` + strings.Replace(goodRow, `"a.one"`, `"b.one"`, 1) + `]`
	schemas := `"schemas": {"defs.schema.json": {}, "a.one.schema.json": {"type": "object"}, "b.one.schema.json": {"type": "object"}}`
	tb, err := parse(doc("1", rows, schemas))
	if err != nil {
		t.Fatal(err)
	}
	if got := tb.Names(); !reflect.DeepEqual(got, []string{"a.one", "b.one"}) {
		t.Fatalf("names = %v", got)
	}
}
