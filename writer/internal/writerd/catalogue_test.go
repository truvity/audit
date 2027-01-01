package writerd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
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
		`"issuer":{"$ref":"defs.schema.json#/$defs/ident"},"lost":{"$ref":"defs.schema.json#/$defs/lost"}}}`,
	"x.y": `{"type":"object","maxProperties":8}`,
}

const exampleDefs = `{"$schema":"https://json-schema.org/draft/2020-12/schema","$defs":{` +
	`"word":{"type":"string","pattern":"^[a-z0-9][a-z0-9_.-]{0,63}$"},` +
	`"ident":{"type":"string","pattern":"^[A-Za-z0-9._:/+=@~*-]{1,256}$"},` +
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

// exampleChecker is a checker whose AuditCatalogue is the example one.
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
	// gate@dev is the one emitter allowed to write a verified workload caller (record 0039): the gate project of the scope.
	return checker{scope: "dev", project: testProject, actions: actions, schemas: s, declared: audit.DeclaredOf(files),
		workloadEmitters: map[string]struct{}{exampleGate: {}}}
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
			emitter := ex.Actor
			// A verified caller, or the unknown caller of a gate's refusal: the emitter is the gate, not the actor.
			if audit.CanonicalWorkloadName(ex.Actor) || ex.Actor == "unknown" {
				emitter = exampleGate
			}
			if _, rej := c.check(ex.UID, emitter, []byte(ex.Expected)); rej != nil {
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
			_, rej := c.check(base.UID, base.Actor, mutate(tc.f))
			if rej == nil || rej.Reason != reasonSchema || rej.Path != tc.path {
				t.Fatalf("rejection = %v, want schema at %s", rej, tc.path)
			}
		})
	}
	// And one that is valid, with lost beside the members: the note of lost facts is part of the record.
	ok := mutate(func(s map[string]any) {
		s["lost"] = map[string]any{"process": "0123456789abcdef", "total": int64(3), "since": int64(1793750400000)}
	})
	if _, rej := c.check(base.UID, base.Actor, ok); rej != nil {
		t.Fatalf("a record with the note of lost facts: %v", rej)
	}
}

// exampleGate is the emitter that the example checker lists for type 4.
const exampleGate = "gate@dev"

// The cases of the vectors that name a verified workload caller (record 0038): the issuer member present, and absent.
const (
	exampleVerifiedWithIssuer = "a verified workload caller is the actor: its canonical name in clear, type 4, and the issuer is a member of the product object"
	exampleVerifiedNoIssuer   = "a verified workload caller with no issuer member"
)

// verifies: REQ-AUDIT-090, REQ-AUDIT-113
//
// A record whose actor is a workload that a gate or a seal host verified (record 0038) is accepted when the emitter that the
// transport saw is another component: the actor is type 4 and a canonical workload name, and the issuer is an optional member
// of the product object. The projection of the entry carries the type.
func TestTheWriterAcceptsAVerifiedWorkloadCallerAsTheActor(t *testing.T) {
	c := exampleChecker(t)
	for _, name := range []string{exampleVerifiedWithIssuer, exampleVerifiedNoIssuer} {
		ex := exampleOf(t, name)
		info, rej := c.check(ex.UID, exampleGate, []byte(ex.Expected))
		if rej != nil {
			t.Fatalf("%s: refused: %v", name, rej)
		}
		if info.actorTypeID != audit.UserTypeWorkload || info.actorUID != ex.Actor || !audit.CanonicalWorkloadName(ex.Actor) {
			t.Errorf("%s: actor = %d %q", name, info.actorTypeID, info.actorUID)
		}
	}
}

// verifies: REQ-AUDIT-090, REQ-AUDIT-113
//
// Only a listed emitter may write a type 4 actor, so that one actor still cannot write as another. An emitter that is not listed is
// refused with the reason emitter, whether it is another component, the workload itself or a component of another scope; and the
// default configuration, which lists none, refuses every type 4 record, the gate's too.
func TestOnlyAListedEmitterMayWriteAVerifiedWorkloadCaller(t *testing.T) {
	c := exampleChecker(t)
	ex := exampleOf(t, exampleVerifiedWithIssuer)
	for _, emitter := range []string{"key@dev", "store@dev", ex.Actor, "gate@prod", "Gate@dev", ""} {
		_, rej := c.check(ex.UID, emitter, []byte(ex.Expected))
		if rej == nil || rej.Reason != reasonEmitter || rej.Path != "actor.user.uid" {
			t.Errorf("emitter %q: rejection = %v, want emitter at actor.user.uid", emitter, rej)
		}
	}
	if _, rej := c.check(ex.UID, exampleGate, []byte(ex.Expected)); rej != nil {
		t.Fatalf("the listed emitter: %v", rej)
	}
	// The default: nothing is listed, and not even the gate may.
	c.workloadEmitters = nil
	if _, rej := c.check(ex.UID, exampleGate, []byte(ex.Expected)); rej == nil || rej.Reason != reasonEmitter {
		t.Fatalf("the default configuration: rejection = %v, want emitter", rej)
	}
	// A type 3 actor is not affected by the list: it is still the emitter.
	minimal := exampleOf(t, exampleMinimal)
	if _, rej := c.check(minimal.UID, minimal.Actor, []byte(minimal.Expected)); rej != nil {
		t.Fatalf("a component's own record: %v", rej)
	}
}

func TestTheListOfWorkloadEmittersIsHeldToItsForm(t *testing.T) {
	set, err := workloadEmitters([]string{"gate@dev", "gate-2@dev"}, "dev")
	if err != nil || len(set) != 2 {
		t.Fatalf("set = %v, err = %v", set, err)
	}
	if set, err = workloadEmitters(nil, "dev"); err != nil || len(set) != 0 {
		t.Fatalf("the default is empty: %v, %v", set, err)
	}
	for _, bad := range []string{"", "gate", "gate@", "@dev", "gate@prod", "Gate@dev", "gate@dev@dev", "spiffe://example.org/k8s/prod/ns/billing/sa/api", "ga te@dev"} {
		if _, err := workloadEmitters([]string{"gate@dev", bad}, "dev"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// verifies: REQ-AUDIT-090, REQ-AUDIT-113
//
// What the writer refuses of a verified caller: a type 4 actor whose uid is not a canonical name (a pseudonym, a component name,
// an e-mail address, a name of another shape, one above the cap), and a name that is canonical under another type, which the
// rule of the emitter still holds to the emitter that the transport saw. A malformed issuer is refused by the schema of the
// action, and the refusal names the member and never a value.
func TestTheWriterRefusesAVerifiedCallerThatIsNotWellFormed(t *testing.T) {
	c := exampleChecker(t)
	base := exampleOf(t, exampleVerifiedWithIssuer)
	mutate := func(f func(r map[string]any)) []byte {
		v, err := parseStrict([]byte(base.Expected))
		if err != nil {
			t.Fatal(err)
		}
		f(v.(map[string]any))
		return canonical(t, v)
	}
	user := func(r map[string]any) map[string]any { return r["actor"].(map[string]any)["user"].(map[string]any) }
	for name, tc := range map[string]struct {
		f            func(map[string]any)
		reason, path string
	}{
		"a pseudonym":       {func(r map[string]any) { user(r)["uid"] = "p1.202611.AAAAAAAAAAAAAAAAAAAAAA" }, reasonSchema, "actor.user.uid"},
		"a component name":  {func(r map[string]any) { user(r)["uid"] = "gate@dev" }, reasonSchema, "actor.user.uid"},
		"an e-mail address": {func(r map[string]any) { user(r)["uid"] = "alice@example.com" }, reasonSchema, "actor.user.uid"},
		"three path pairs":  {func(r map[string]any) { user(r)["uid"] = "spiffe://example.org/k8s/prod/ns/billing" }, reasonSchema, "actor.user.uid"},
		"a wildcard":        {func(r map[string]any) { user(r)["uid"] = "spiffe://example.org/k8s/prod/ns/*/sa/api" }, reasonSchema, "actor.user.uid"},
		"a name above the cap": {func(r map[string]any) {
			user(r)["uid"] = "spiffe://" + strings.Repeat("a.", 130) + "org/k8s/prod/ns/billing/sa/api"
		}, reasonSchema, "actor.user.uid"},
		"a canonical name of type 3":  {func(r map[string]any) { user(r)["type_id"] = int64(3) }, reasonEmitter, "actor.user.uid"},
		"a type that is not a number": {func(r map[string]any) { user(r)["type_id"] = "4" }, reasonEmitter, "actor.user.uid"},
		"an issuer with a space": {func(r map[string]any) {
			r["unmapped"].(map[string]any)["example"].(map[string]any)["issuer"] = "an issuer"
		}, reasonSchema, "unmapped.example.issuer"},
		"an issuer of 257 bytes": {func(r map[string]any) {
			r["unmapped"].(map[string]any)["example"].(map[string]any)["issuer"] = strings.Repeat("a", 257)
		}, reasonSchema, "unmapped.example.issuer"},
	} {
		t.Run(name, func(t *testing.T) {
			_, rej := c.check(base.UID, exampleGate, mutate(tc.f))
			if rej == nil || rej.Reason != tc.reason || rej.Path != tc.path {
				t.Fatalf("rejection = %v, want %s at %s", rej, tc.reason, tc.path)
			}
			for _, leak := range []string{"AAAA", "alice", "an issuer", "spiffe"} {
				if strings.Contains(rej.Error(), leak) {
					t.Fatalf("a refusal repeats a value: %v", rej)
				}
			}
		})
	}
}

// verifies: REQ-AUDIT-090
//
// A gate records every refusal, and a refusal names no verified caller: its actor is `unknown` with type 0 (record 0039, "A refusal
// names no verified caller"). The writer takes such an actor only from an emitter of the workload list, on class 6003 API Activity
// with the status Failure. Every other `unknown`, and every other uid of type 0 that is not the emitter, is refused as before with
// the reason emitter; `unknown` of type 4 still fails the canonical name; and a type 4 actor from a listed emitter is taken on a
// success and on a failure alike.
func TestAListedEmitterMayWriteTheUnknownActorOfAGatesRefusal(t *testing.T) {
	const uid = "0192e8b0-0000-7000-8000-000000000001"
	const caller = "spiffe://example.org/k8s/prod/ns/billing/sa/api"
	failure, success := int64(audit.StatusFailure), int64(audit.StatusSuccess)
	// record is the record of validRecord with the actor, the class and the status given; a nil type leaves actor.user.type_id out.
	record := func(actor string, typeID, class, status any) []byte {
		r := validRecord()
		u := map[string]any{"uid": actor}
		if typeID != nil {
			u["type_id"] = typeID
		}
		r["actor"] = map[string]any{"user": u}
		r["class_uid"], r["status_id"] = class, status
		if c, ok := class.(int64); ok {
			r["category_uid"], r["type_uid"] = c/1000, c*100+99
		}
		return canonical(t, r)
	}
	c := testChecker()
	c.workloadEmitters = map[string]struct{}{exampleGate: {}}
	for _, tc := range []struct {
		name         string
		emitter      string
		rec          []byte
		reason, path string // empty when the record is accepted
	}{
		{"the refusal of a gate, from the listed emitter", exampleGate, record("unknown", int64(0), int64(6003), failure), "", ""},
		{"a type 4 success from the listed emitter", exampleGate, record(caller, int64(audit.UserTypeWorkload), int64(6003), success), "", ""},
		{"a type 4 failure from the listed emitter", exampleGate, record(caller, int64(audit.UserTypeWorkload), int64(6003), failure), "", ""},

		{"a refusal from an emitter that is not listed", "key@dev", record("unknown", int64(0), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"a refusal from the gate of another scope", "gate@prod", record("unknown", int64(0), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"a refusal on class 3002", exampleGate, record("unknown", int64(0), int64(3002), failure), reasonEmitter, "actor.user.uid"},
		{"a refusal on class 6002", exampleGate, record("unknown", int64(0), int64(6002), failure), reasonEmitter, "actor.user.uid"},
		{"a class that is not a number", exampleGate, record("unknown", int64(0), "6003", failure), reasonEmitter, "actor.user.uid"},
		{"a success", exampleGate, record("unknown", int64(0), int64(6003), success), reasonEmitter, "actor.user.uid"},
		{"a status of 99", exampleGate, record("unknown", int64(0), int64(6003), int64(99)), reasonEmitter, "actor.user.uid"},
		{"a status that is not a number", exampleGate, record("unknown", int64(0), int64(6003), "2"), reasonEmitter, "actor.user.uid"},
		{"unknown of type 1", exampleGate, record("unknown", int64(1), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"unknown of type 3", exampleGate, record("unknown", int64(3), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"unknown of type 99", exampleGate, record("unknown", int64(99), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"unknown with no type", exampleGate, record("unknown", nil, int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"unknown with a type that is not a number", exampleGate, record("unknown", "0", int64(6003), failure), reasonEmitter, "actor.user.uid"},

		{"type 0 of another uid", exampleGate, record("key@dev", int64(0), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"type 0 of another case", exampleGate, record("Unknown", int64(0), int64(6003), failure), reasonEmitter, "actor.user.uid"},
		{"type 0 of a caller's name", exampleGate, record(caller, int64(0), int64(6003), failure), reasonEmitter, "actor.user.uid"},

		{"unknown of type 4", exampleGate, record("unknown", int64(audit.UserTypeWorkload), int64(6003), failure), reasonSchema, "actor.user.uid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, rej := c.check(uid, tc.emitter, tc.rec)
			if tc.reason == "" {
				if rej != nil {
					t.Fatalf("refused: %v", rej)
				}
				return
			}
			if rej == nil || rej.Reason != tc.reason || rej.Path != tc.path {
				t.Fatalf("info = %+v, rejection = %v, want %s at %s", info, rej, tc.reason, tc.path)
			}
		})
	}
	// The projection of a gate's refusal carries what the record says: the entry's envelope holds type 0, the class and the status.
	info, rej := c.check(uid, exampleGate, record("unknown", int64(0), int64(6003), failure))
	if rej != nil || info.actorUID != "unknown" || info.actorTypeID != 0 || info.classUID != 6003 || info.statusID != failure {
		t.Fatalf("info = %+v, rejection = %v", info, rej)
	}
	// The default lists no emitter, and refuses the gate's refusal as it refuses a type 4 actor.
	c.workloadEmitters = nil
	if _, rej := c.check(uid, exampleGate, record("unknown", int64(0), int64(6003), failure)); rej == nil ||
		rej.Reason != reasonEmitter || rej.Path != "actor.user.uid" {
		t.Fatalf("the default configuration: rejection = %v, want emitter at actor.user.uid", rej)
	}
}

// exampleGateRefusal is the case of the vectors that the emitters build from an event with UnverifiedCaller (record 0039).
const exampleGateRefusal = "a receiving gate's refusal of a caller it could not verify: the actor is unknown, type 0"

// verifies: REQ-AUDIT-090, REQ-AUDIT-113
//
// The record that the emitters build for a gate's refusal of a caller it could not verify (Event.UnverifiedCaller, the shared
// vectors) is the record the writer takes from a listed emitter: `unknown` with type 0, class 6003, status Failure. From an emitter
// that is not listed, or with the default configuration, it is refused with the reason emitter.
func TestTheWriterTakesTheGateRefusalTheEmittersBuild(t *testing.T) {
	c := exampleChecker(t)
	ex := exampleOf(t, exampleGateRefusal)
	info, rej := c.check(ex.UID, exampleGate, []byte(ex.Expected))
	if rej != nil {
		t.Fatalf("refused: %v", rej)
	}
	if info.actorUID != "unknown" || info.actorTypeID != 0 || info.classUID != 6003 || info.statusID != int64(audit.StatusFailure) {
		t.Fatalf("info = %+v", info)
	}
	for _, emitter := range []string{"gate@prod", "key@dev", "Gate@dev"} {
		if _, rej := c.check(ex.UID, emitter, []byte(ex.Expected)); rej == nil || rej.Reason != reasonEmitter || rej.Path != "actor.user.uid" {
			t.Errorf("emitter %q: rejection = %v, want emitter at actor.user.uid", emitter, rej)
		}
	}
	c.workloadEmitters = nil
	if _, rej := c.check(ex.UID, exampleGate, []byte(ex.Expected)); rej == nil || rej.Reason != reasonEmitter {
		t.Fatalf("the default configuration: rejection = %v, want emitter", rej)
	}
}

// verifies: REQ-AUDIT-298
//
// A record of any release that is a semantic version is taken, whatever the release of the catalogue is; one whose
// release is not a version is refused with `release`, and one with no release with `schema`.
func TestTheWriterRefusesARecordForItsReleaseOnlyWhenItIsNoVersion(t *testing.T) {
	c := exampleChecker(t)
	base := exampleOf(t, exampleMinimal)
	at := func(version string) *rejection {
		v, err := parseStrict([]byte(base.Expected))
		if err != nil {
			t.Fatal(err)
		}
		v.(map[string]any)["metadata"].(map[string]any)["product"].(map[string]any)["version"] = version
		_, rej := c.check(base.UID, "key@dev", canonical(t, v))
		return rej
	}
	for _, v := range []string{"0.0.0-dev", "1.9.0", "2.3.0-rc.1", "2.3.0+build.5", "2.10.0", "9999.0.0"} {
		if rej := at(v); rej != nil {
			t.Errorf("release %s: refused: %v", v, rej)
		}
	}
	for _, v := range []string{"not-a-version", "2.3", "v2.3.0"} {
		if rej := at(v); rej == nil || rej.Reason != reasonRelease || rej.Path != "metadata.product.version" {
			t.Errorf("release %s: rejection = %v, want release", v, rej)
		}
	}
	if rej := at(""); rej == nil || rej.Reason != reasonSchema || rej.Path != "metadata.product.version" {
		t.Errorf("no release: rejection = %v, want schema", rej)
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

// verifies: REQ-AUDIT-298, REQ-AUDIT-149
//
// The releases the writer takes and refuses, of a record and of a catalogue, are the shared corpus of the emitters
// (emitter/vectors/semver-vectors.json): a release is read the same way everywhere.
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
	c := exampleChecker(t)
	base := exampleOf(t, exampleMinimal)
	at := func(version string) *rejection {
		v, err := parseStrict([]byte(base.Expected))
		if err != nil {
			t.Fatal(err)
		}
		v.(map[string]any)["metadata"].(map[string]any)["product"].(map[string]any)["version"] = version
		_, rej := c.check(base.UID, "key@dev", canonical(t, v))
		return rej
	}
	for _, s := range f.Accept {
		if rej := at(s); rej != nil {
			t.Errorf("record release %q refused: %v", s, rej)
		}
		if err := CheckCatalogue(*openCatalogue(s, "key.sign")); err != nil {
			t.Errorf("catalogue release %q refused: %v", s, err)
		}
	}
	for _, s := range f.Reject {
		if rej := at(s); rej == nil {
			t.Errorf("record release %q taken", s)
		}
		if err := CheckCatalogue(*openCatalogue(s, "key.sign")); err == nil {
			t.Errorf("catalogue release %q taken", s)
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
			_, rej := c.check(base.UID, base.Actor, []byte(base.Expected))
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
