package catalogue

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/truvity/audit/config"
	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
	"github.com/truvity/audit/emitter/emitterblock"
)

const tableDoc = `{
  "version": 1,
  "rows": [
    {"name": "example.read", "component": "reader", "class": 6003, "activities": [{"id": 99, "name": "Read"}], "outcomes": ["success"]},
    {"name": "example.write", "component": "writer", "class": 6003, "activities": [{"id": 99, "name": "Write"}], "outcomes": ["success"],
     "meters": [{"name": "example.bytes", "unit": "byte", "kind": "count"},
                {"name": "example.old", "unit": "call", "kind": "count", "retired": true}]}
  ],
  "schemas": {
    "defs.schema.json": {"$defs": {"id": {"type": "string", "maxLength": 8}}},
    "example.read.schema.json": {"type": "object", "required": ["a", "b"]},
    "example.write.schema.json": {"type": "object"}
  }
}`

// mark stands for text of the document: no log line may hold it.
const mark = "markedoutsidetext"

// good is a catalogue that holds the table, written otherwise: other order of members and other spaces.
func good() *configv1alpha1.AuditCatalogue {
	return &configv1alpha1.AuditCatalogue{
		Release: "1.0.0", Policy: 1,
		Actions: []string{"example.write", "example.read", "example.more"},
		Schemas: []*configv1alpha1.AuditSchema{
			{Name: "defs.schema.json", Json: `{ "$defs": { "id": { "maxLength": 8.0, "type": "string" } } }`},
			{Name: "example.read.schema.json", Json: "{\"required\":[\"a\",\"b\"],\n \"type\":\"object\"}"},
			{Name: "example.write.schema.json", Json: `{"type":"object"}`},
			{Name: "example.more.schema.json", Json: `{"type":"object"}`},
		},
		ActionMeters: []*configv1alpha1.ActionMeters{{Action: "example.write", Meters: []string{"example.old", "example.bytes"}}},
	}
}

func newTable(t *testing.T) Table {
	t.Helper()
	parsed, err := emitterblock.ParseTable(strings.NewReader(tableDoc))
	if err != nil {
		t.Fatal(err)
	}
	table, err := NewTable(parsed, []byte(tableDoc))
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestCompare(t *testing.T) {
	t.Parallel()
	table := newTable(t)
	schema := func(i int, text string) func(*configv1alpha1.AuditCatalogue) {
		return func(c *configv1alpha1.AuditCatalogue) { c.Schemas[i].Json = text }
	}
	meters := func(names ...string) func(*configv1alpha1.AuditCatalogue) {
		return func(c *configv1alpha1.AuditCatalogue) { c.ActionMeters[0].Meters = names }
	}
	for name, tc := range map[string]struct {
		change func(*configv1alpha1.AuditCatalogue)
		want   []Difference
	}{
		"the same, and more": {change: func(*configv1alpha1.AuditCatalogue) {}},
		"an action is missing": {func(c *configv1alpha1.AuditCatalogue) { c.Actions = []string{"example.write"} },
			[]Difference{{"example.read", ReasonAction}}},
		"another type": {schema(2, `{"type":"string"}`), []Difference{{"example.write", ReasonSchema}}},
		"one member more": {schema(2, `{"type":"object","title":"`+mark+`"}`),
			[]Difference{{"example.write", ReasonSchema}}},
		"a list in another order": {schema(1, `{"type":"object","required":["b","a"]}`), []Difference{{"example.read", ReasonSchema}}},
		"other definitions":       {schema(0, `{"$defs":{"id":{"type":"string","maxLength":9}}}`), []Difference{{"", ReasonDefs}}},
		"a meter is missing":      {meters("example.bytes"), []Difference{{"example.write", ReasonMeters}}},
		"a meter more":            {meters("example.bytes", "example.old", "example.new"), []Difference{{"example.write", ReasonMeters}}},
		"no meters":               {func(c *configv1alpha1.AuditCatalogue) { c.ActionMeters = nil }, []Difference{{"example.write", ReasonMeters}}},
		"meters of an action without": {func(c *configv1alpha1.AuditCatalogue) {
			c.ActionMeters = append(c.ActionMeters, &configv1alpha1.ActionMeters{Action: "example.read", Meters: []string{"example.bytes"}})
		}, []Difference{{"example.read", ReasonMeters}}},
	} {
		c := good()
		tc.change(c)
		if got := table.Compare(c); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// logBuffer is a log that the follower's goroutine writes and the test reads.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// publish writes the catalogue as the file source reads it, by a rename, so that no half of it is read.
func publish(t *testing.T, dir string, seq int, c *configv1alpha1.AuditCatalogue) {
	t.Helper()
	var schemas, meters []map[string]any
	for _, s := range c.Schemas {
		schemas = append(schemas, map[string]any{"name": s.Name, "json": s.Json})
	}
	for _, m := range c.ActionMeters {
		meters = append(meters, map[string]any{"action": m.Action, "meters": m.Meters})
	}
	data, err := json.Marshal(map[string]any{"kind": "AuditCatalogue", "seq": seq, "payload": map[string]any{"default": map[string]any{
		"release": c.Release, "policy": c.Policy, "actions": c.Actions, "schemas": schemas, "action_meters": meters}}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, data)
}

func write(t *testing.T, dir string, data []byte) {
	t.Helper()
	tmp := filepath.Join(dir, "tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "audit-catalogue.json")); err != nil {
		t.Fatal(err)
	}
}

func follow(t *testing.T, dir string) (*Follower, *logBuffer) {
	t.Helper()
	logs := &logBuffer{}
	f := NewFollower(config.SourceOptions{ConfigDir: dir}, newTable(t), slog.New(slog.NewJSONHandler(logs, nil)))
	f.firstRetry, f.lastRetry, f.every = time.Millisecond, 5*time.Millisecond, time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return f, logs
}

// await waits for the status, and then a few passes more, in which it must stay.
func await(t *testing.T, f *Follower, want Status) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); f.Status() != want; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the status is %+v, want %+v", f.Status(), want)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if got := f.Status(); got != want {
		t.Fatalf("the status moved on to %+v from %+v", got, want)
	}
}

func lines(logs *logBuffer, msg string) int { return strings.Count(logs.String(), `"msg":"`+msg+`"`) }

func TestFollowFromNoDocumentToAgreement(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f, logs := follow(t, dir)
	// A follower that has not tried yet is Unread too: only the line says that the first try is over.
	for end := time.Now().Add(5 * time.Second); lines(logs, "the catalogue is not taken") == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the first try is not logged:\n%s", logs)
		}
	}
	await(t, f, Status{State: Unread})

	write(t, dir, []byte(`{"kind":"AuditCatalogue","seq":1,"payload":{"default":{"`+mark+`":1}}}`))
	await(t, f, Status{State: Refused})

	c := good()
	c.Schemas[2].Json = `{"type":"string","title":"` + mark + `"}`
	publish(t, dir, 1, c)
	await(t, f, Status{State: Differs})

	publish(t, dir, 2, good())
	await(t, f, Status{State: Agrees, Agreed: true})

	// One line for each change, and none for a pass that changes nothing.
	for msg, want := range map[string]int{"the catalogue is not taken": 2, "the table and the catalogue disagree": 1,
		"the table and the catalogue agree": 1} {
		if got := lines(logs, msg); got != want {
			t.Errorf("%q is logged %d times, want %d:\n%s", msg, got, want, logs)
		}
	}
	if !strings.Contains(logs.String(), `"action":"example.write","reason":"schema","count":1`) {
		t.Errorf("the difference is not named:\n%s", logs)
	}
	if strings.Contains(logs.String(), mark) {
		t.Errorf("the log holds text of the document:\n%s", logs)
	}
}

// TestFollowAfterAgreement: what comes after an agreement never takes it back.
func TestFollowAfterAgreement(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	publish(t, dir, 1, good())
	f, logs := follow(t, dir)
	await(t, f, Status{State: Agrees, Agreed: true})

	c := good()
	c.Actions = []string{"example.write", "example.more"}
	c.Schemas = slices.Delete(c.Schemas, 1, 2)
	publish(t, dir, 2, c)
	await(t, f, Status{State: Differs, Agreed: true})
	if got := lines(logs, "the table and the catalogue disagree"); got != 1 {
		t.Errorf("the disagreement is logged %d times, want 1:\n%s", got, logs)
	}

	write(t, dir, []byte("{"+mark))
	await(t, f, Status{State: Refused, Agreed: true})

	if err := os.Remove(filepath.Join(dir, "audit-catalogue.json")); err != nil {
		t.Fatal(err)
	}
	await(t, f, Status{State: Unread, Agreed: true})

	// The document in force is served again: the source answers "unchanged", and the state is said all the same.
	publish(t, dir, 2, c)
	await(t, f, Status{State: Differs, Agreed: true})
	if strings.Contains(logs.String(), mark) {
		t.Errorf("the log holds text of the document:\n%s", logs)
	}
}

func TestFollowADirectoryThatIsNotThereYet(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "later")
	f, _ := follow(t, dir)
	await(t, f, Status{State: Unread})
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	publish(t, dir, 1, good())
	await(t, f, Status{State: Agrees, Agreed: true})
}
