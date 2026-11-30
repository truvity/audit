package writerd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	audit "github.com/truvity/audit/emitter"
)

// The catalogue of these tests is a catalogue of the example product of the emitter's shared vectors
// (emitter/vectors/record-vectors.json), with schemas in the shape a generator makes and within the schema policy: the
// metadata names the action and the product, and the product object unmapped.example is closed. A product's own table
// and vectors stay with the product (docs/reference/action-table-and-catalogue.md, "Conformance vectors"): sluis's are
// tested in sluis.

// recordVectors is the file of the shared record vectors of the emitter module.
const recordVectors = "../../../emitter/vectors/record-vectors.json"

// exampleProductObjects is the schema of unmapped.example of each action of the vectors.
var exampleProductObjects = map[string]string{
	"key.open": `{"type":"object","additionalProperties":false,"required":["approver","key","ok"],"properties":{` +
		`"actor_chain":{"type":"array","maxItems":8,"items":{"$ref":"defs.schema.json#/$defs/actor"}},` +
		`"approver":{"$ref":"defs.schema.json#/$defs/actor"},"key":{"type":"object","maxProperties":8},` +
		`"n":{"type":"integer"},"ok":{"type":"boolean"},"lost":{"$ref":"defs.schema.json#/$defs/lost"}}}`,
	"key.sign": `{"type":"object","additionalProperties":false,"properties":{"purpose":{"$ref":"defs.schema.json#/$defs/word"},` +
		`"key_id":{"$ref":"defs.schema.json#/$defs/word"},"caller":{"$ref":"defs.schema.json#/$defs/word"},` +
		`"lost":{"$ref":"defs.schema.json#/$defs/lost"}}}`,
	"x.y": `{"type":"object","maxProperties":8}`,
}

const exampleDefs = `{"$schema":"https://json-schema.org/draft/2020-12/schema","$defs":{` +
	`"word":{"type":"string","pattern":"^[a-z0-9][a-z0-9_.-]{0,63}$"},` +
	`"actor":{"type":"string","pattern":"^[a-z0-9][a-z0-9_.-]{0,63}@[a-z0-9][a-z0-9_.-]{0,63}$"},` +
	`"lost":{"type":"object","additionalProperties":false,"required":["process","since","total"],"properties":{` +
	`"process":{"type":"string","pattern":"^[0-9a-f]{16}$"},"since":{"type":"integer","minimum":0,"maximum":9007199254740991},` +
	`"total":{"type":"integer","minimum":1,"maximum":9007199254740991}}}}}`

// exampleFiles are the schema documents of the example catalogue: the shared definitions and one document for each action of
// the vectors.
func exampleFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{audit.DefsName: exampleDefs}
	for _, ex := range exampleCases(t) {
		if _, done := files[ex.Action+".schema.json"]; done {
			continue
		}
		obj, ok := exampleProductObjects[ex.Action]
		if !ok {
			obj = `{"type":"object","additionalProperties":false}`
		}
		files[ex.Action+".schema.json"] = fmt.Sprintf(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object",`+
			`"required":["metadata"],"properties":{"metadata":{"type":"object","required":["event_code","product"],"properties":{`+
			`"event_code":{"const":%q},"product":{"type":"object","required":["name"],"properties":{"name":{"const":"example"}}}}},`+
			`"unmapped":{"type":"object","additionalProperties":false,"properties":{"example":%s}}}}`, ex.Action, obj)
	}
	return files
}

// exampleCatalogue is the AuditCatalogue of a release with the example schemas, as a generator makes the document.
func exampleCatalogue(t *testing.T, release string) *AuditCatalogue {
	t.Helper()
	c := &AuditCatalogue{Release: release, Policy: audit.PolicyVersion, Schemas: exampleFiles(t)}
	for _, ex := range exampleCases(t) {
		c.Actions = append(c.Actions, ex.Action)
	}
	return c
}

// exampleChecker is a checker whose AuditCatalogue is the example one, at a release that covers every vector.
func exampleChecker(t *testing.T) checker {
	t.Helper()
	files, actions := exampleFiles(t), catalogue{}
	for _, ex := range exampleCases(t) {
		actions[ex.Action] = struct{}{}
	}
	if len(actions) < 8 {
		t.Fatalf("%d actions: the vectors lost their cases", len(actions))
	}
	s, err := audit.ParseSchemas(files)
	if err != nil {
		t.Fatal(err)
	}
	return checker{scope: "dev", project: testProject, release: "v9.0.0", actions: actions, schemas: s}
}

type exampleCase struct {
	Name     string `json:"name"`
	UID      string `json:"uid"`
	Expected string `json:"expected"`
	// Action and Actor are read from the expected record: the action, and the emitter the transport would name.
	Action, Actor string
}

func exampleCases(t *testing.T) []exampleCase {
	t.Helper()
	b, err := os.ReadFile(recordVectors)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []exampleCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	for i, c := range f.Cases {
		var r struct {
			Metadata struct {
				EventCode string `json:"event_code"`
			} `json:"metadata"`
			Actor struct {
				User struct {
					UID string `json:"uid"`
				} `json:"user"`
			} `json:"actor"`
		}
		if err := json.Unmarshal([]byte(c.Expected), &r); err != nil {
			t.Fatal(err)
		}
		f.Cases[i].Action, f.Cases[i].Actor = r.Metadata.EventCode, r.Actor.User.UID
	}
	return f.Cases
}

// exampleOf is the case of the vectors with the name.
func exampleOf(t *testing.T, name string) exampleCase {
	t.Helper()
	for _, ex := range exampleCases(t) {
		if ex.Name == name {
			return ex
		}
	}
	t.Fatalf("no case %q in the vectors", name)
	return exampleCase{}
}

// The cases of the vectors the tests below change: a record whose product object has required members, and a minimal one.
const (
	exampleWithObject = "a failure with tenant, correlation id and a person"
	exampleMinimal    = "a minimal success"
)

// verifies: REQ-AUDIT-113
//
// The writer accepts every record of the shared vectors against a catalogue of their product, as the emitter of that
// component sends it: the records the emitters make pass the writer's checks and the schemas of their actions.
func TestTheWriterAcceptsTheExampleOfEveryActionAgainstTheCatalogue(t *testing.T) {
	c := exampleChecker(t)
	for _, ex := range exampleCases(t) {
		t.Run(ex.Name, func(t *testing.T) {
			if _, rej := c.check(ex.UID, ex.Actor, []byte(ex.Expected), 0); rej != nil {
				t.Fatalf("refused: %v", rej)
			}
		})
	}
}

// verifies: REQ-AUDIT-113
//
// The negative cases of the product object through the writer: a member the action lacks, a required member missing, a
// value of the wrong type or shape, `lost` of the wrong shape. The refusal names the member and never a value.
func TestTheWriterRefusesAProductObjectThatDoesNotValidate(t *testing.T) {
	c := exampleChecker(t)
	base := exampleOf(t, exampleWithObject)
	mutate := func(f func(product map[string]any)) []byte {
		v, err := parseStrict([]byte(base.Expected))
		if err != nil {
			t.Fatal(err)
		}
		u := v.(map[string]any)["unmapped"].(map[string]any)["example"].(map[string]any)
		f(u)
		return canonical(t, v)
	}
	for name, tc := range map[string]struct {
		f    func(map[string]any)
		path string
	}{
		"a member the action lacks": {func(s map[string]any) { s["extra"] = "x" }, "unmapped.example"},
		"a required member missing": {func(s map[string]any) { delete(s, "key") }, "unmapped.example"},
		"an integer for a string":   {func(s map[string]any) { s["approver"] = int64(7) }, "unmapped.example.approver"},
		"a name with a space":       {func(s map[string]any) { s["approver"] = "a secret value" }, "unmapped.example.approver"},
		"lost of the wrong shape":   {func(s map[string]any) { s["lost"] = "3" }, "unmapped.example.lost"},
		"lost with a total of zero": {func(s map[string]any) {
			s["lost"] = map[string]any{"process": "0123456789abcdef", "total": int64(0), "since": int64(1)}
		}, "unmapped.example.lost.total"},
	} {
		t.Run(name, func(t *testing.T) {
			_, rej := c.check(base.UID, base.Actor, mutate(tc.f), 0)
			if rej == nil || rej.Reason != reasonSchema || rej.Path != tc.path {
				t.Fatalf("rejection = %v, want schema at %s", rej, tc.path)
			}
		})
	}
	// And one that is valid, with lost beside the members: the note of lost facts is part of the record.
	ok := mutate(func(s map[string]any) {
		s["lost"] = map[string]any{"process": "0123456789abcdef", "total": int64(3), "since": int64(1793750400000)}
	})
	if _, rej := c.check(base.UID, base.Actor, ok, 0); rej != nil {
		t.Fatalf("a record with the note of lost facts: %v", rej)
	}
}

// verifies: REQ-AUDIT-146
//
// A record of a release newer than the catalogue's is kept aside, and one that is not a version too; the same release
// and older ones, prereleases included, are taken: the catalogue only grows within a major version (REQ-AUDIT-119).
func TestTheWriterRefusesARecordOfAReleaseNewerThanTheCatalogue(t *testing.T) {
	c := exampleChecker(t)
	c.release = "v2.3.0"
	base := exampleOf(t, exampleMinimal)
	at := func(version string) *rejection {
		v, err := parseStrict([]byte(base.Expected))
		if err != nil {
			t.Fatal(err)
		}
		v.(map[string]any)["metadata"].(map[string]any)["product"].(map[string]any)["version"] = version
		_, rej := c.check(base.UID, "key@dev", canonical(t, v), 0)
		return rej
	}
	for _, v := range []string{"2.3.0", "2.2.9", "2.3.0-rc.1", "1.9.0", "2.3.0+build.5", "0.0.0-dev"} {
		if rej := at(v); rej != nil {
			t.Errorf("release %s: refused: %v", v, rej)
		}
	}
	for _, v := range []string{"2.3.1", "2.4.0", "3.0.0", "2.10.0", "not-a-version", "2.3", "v2.3.0"} {
		if rej := at(v); rej == nil || rej.Reason != reasonRelease || rej.Path != "metadata.product.version" {
			t.Errorf("release %s: rejection = %v, want release", v, rej)
		}
	}
}

// verifies: REQ-AUDIT-113, REQ-AUDIT-149
//
// The writer starts on no catalogue it cannot use: an action without its schema, a release that is no version, schemas
// that do not compile. It does not start and says which document, never a value.
func TestStartRefusesACatalogueItCannotUse(t *testing.T) {
	for name, edit := range map[string]func(*AuditCatalogue){
		"an action without its schema": func(c *AuditCatalogue) { delete(c.Schemas, "store.start.schema.json") },
		"a release that is no version": func(c *AuditCatalogue) { c.Release = "latest" },
		"a short release":              func(c *AuditCatalogue) { c.Release = "1.2" },
		"a schema that is not JSON":    func(c *AuditCatalogue) { c.Schemas["key.sign.schema.json"] = "{" },
		"a schema that does not compile": func(c *AuditCatalogue) {
			c.Schemas["key.sign.schema.json"] = `{"type":"nonsense"}`
		},
		"no definitions document":            func(c *AuditCatalogue) { delete(c.Schemas, audit.DefsName) },
		"a policy this writer does not read": func(c *AuditCatalogue) { c.Policy = audit.PolicyVersion + 1 },
		"no policy":                          func(c *AuditCatalogue) { c.Policy = 0 },
		"no action":                          func(c *AuditCatalogue) { c.Actions = nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			c := openCatalogue("0.0.0", "key.sign", "store.start")
			edit(c)
			e.docs.cat = c
			if err := e.writer().Init(context.Background()); err == nil {
				t.Fatal("started on it")
			}
		})
	}
}

// verifies: REQ-AUDIT-146, REQ-AUDIT-149
//
// The releases the writer takes and refuses are the shared corpus of the emitters (emitter/vectors/semver-vectors.json): the
// release of a catalogue is read the same way everywhere, and x/mod orders only what semver.org writes.
func TestTheWriterReadsReleasesAsTheSharedCorpusDoes(t *testing.T) {
	var f struct {
		Accept []string `json:"accept"`
		Reject []string `json:"reject"`
	}
	b, err := os.ReadFile("../../../emitter/vectors/semver-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.Accept {
		if !releaseCovered("v999.0.0", s) {
			t.Errorf("record release %q refused by a catalogue of 999.0.0", s)
		}
	}
	for _, s := range f.Reject {
		if releaseCovered("v999.0.0", s) {
			t.Errorf("record release %q taken", s)
		}
	}
}

// verifies: REQ-AUDIT-113
//
// The backstop of validation is a retry and not a refusal: a validation that does not finish in time (a stalled clock, a CPU
// that a re-sync keeps busy) makes check answer `retry`, which is not a reason of any refusal; and after four timed-out
// validations still running the writer answers `retry` at once, without starting another.
//
// "At once" is asserted without a clock reading that a loaded runner can stretch: the budget is an hour for the records past
// the limit, so a check that starts a validation or waits for its budget cannot answer before the test gives up, and the
// number of validations started is counted.
func TestAValidationThatDoesNotFinishInTimeIsARetryAndNotARefusal(t *testing.T) {
	c := exampleChecker(t)
	release := make(chan struct{})
	defer close(release)
	var started atomic.Int32
	c.valid = func(string, []byte) error { started.Add(1); <-release; return nil } // a stalled clock: it never finishes until the test ends
	c.budget = 20 * time.Millisecond
	c.running = new(atomic.Int32)
	base := exampleOf(t, exampleMinimal)
	for i := 0; i < maxStuck+3; i++ {
		want := "record"
		if i >= maxStuck {
			want = pathStuck // no validation was started: it is no attempt of the record
			c.budget = time.Hour
		}
		answered := make(chan *rejection, 1)
		go func() {
			_, rej := c.check(base.UID, base.Actor, []byte(base.Expected), 0)
			answered <- rej
		}()
		var rej *rejection
		select {
		case rej = <-answered:
		case <-time.After(10 * time.Second):
			t.Fatalf("record %d: no answer in 10 s, want at once (the stuck validations are at the limit, so none may be started or waited for)", i)
		}
		if rej == nil || rej.Reason != reasonRetry || rej.Path != want {
			t.Fatalf("record %d: rejection = %v, want retry at %s", i, rej, want)
		}
	}
	if n := c.running.Load(); n != maxStuck {
		t.Fatalf("%d validations still running, want %d", n, maxStuck)
	}
	// A validation goroutine may be scheduled late on a loaded machine: wait for the four, then count.
	for deadline := time.Now().Add(10 * time.Second); started.Load() < maxStuck && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if n := started.Load(); n != maxStuck {
		t.Fatalf("%d validations started, want %d (none after the limit)", n, maxStuck)
	}
}
