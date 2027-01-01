package writerd

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	audit "github.com/truvity/audit/emitter"
)

// The shared vectors of original_id (record 0050), which the Go emitter and the Rust crate pass too.
const originalVectors = "../../../emitter/vectors/original-id-vectors.json"

type originalCase struct {
	Name       string          `json:"name"`
	OriginalID json.RawMessage `json:"original_id"`
	OK         bool            `json:"ok"`
}

func readOriginal(t *testing.T) (messageID string, cases []originalCase) {
	t.Helper()
	b, err := os.ReadFile(originalVectors)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		MessageID string         `json:"message_id"`
		Cases     []originalCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("the vectors have no cases")
	}
	return f.MessageID, f.Cases
}

// originalValue is the value of a case as the writer's parser reads it.
func originalValue(t *testing.T, c originalCase) any {
	t.Helper()
	v, err := parseStrict(c.OriginalID)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// verifies: REQ-AUDIT-350
//
// The writer takes a record that carries a well-formed original_id against a catalogue whose closed product object does not
// name the member, which is every catalogue made before record 0050, and refuses a malformed one at the member.
func TestTheWriterTakesAWellFormedOriginalIDOfARecord(t *testing.T) {
	c := exampleChecker(t)
	uid, cases := readOriginal(t)
	for _, base := range []exampleCase{exampleOf(t, exampleMinimal), exampleOf(t, exampleWithObject)} {
		for _, tc := range cases {
			t.Run(base.Name+"/"+tc.Name, func(t *testing.T) {
				v, err := parseStrict([]byte(base.Expected))
				if err != nil {
					t.Fatal(err)
				}
				r := v.(map[string]any)
				r["metadata"].(map[string]any)["uid"] = uid
				unmapped, ok := r["unmapped"].(map[string]any)
				if !ok {
					unmapped = map[string]any{}
					r["unmapped"] = unmapped
				}
				object, ok := unmapped["example"].(map[string]any)
				if !ok {
					object = map[string]any{}
					unmapped["example"] = object
				}
				object["original_id"] = originalValue(t, tc)
				_, rej := c.check(uid, base.Actor, canonical(t, v))
				if tc.OK {
					if rej != nil {
						t.Fatalf("refused: %v", rej)
					}
					return
				}
				if rej == nil || rej.Reason != reasonSchema || rej.Path != "unmapped.example.original_id" {
					t.Fatalf("rejection = %v", rej)
				}
			})
		}
	}
}

// verifies: REQ-AUDIT-350
//
// The writer takes a usage event whose data carries a well-formed original_id, and refuses a malformed one at the member.
func TestTheWriterTakesAWellFormedOriginalIDOfAUsageEvent(t *testing.T) {
	uid, cases := readOriginal(t)
	c := checker{scope: testScope, actionMeters: map[string][]string{"key.sign": {"example.requests"}},
		meters: map[string]MeterDecl{"example.requests": {Unit: "requests", Kind: "count"}}}
	info := recordInfo{uid: uid, event: "key.sign", actorUID: "key@" + testScope, statusID: 1, timeMS: 1793750400000}
	events, err := audit.BuildUsage(audit.UsageInput{Component: "key", UID: uid, TimeMS: info.timeMS, Status: audit.StatusSuccess,
		Meters: []audit.Meter{{Name: "example.requests", Unit: "requests", Kind: audit.MeterCount}},
		Usage:  audit.Usage{CustomerID: "cust-1", ProductID: "prod-1", Uses: []audit.Use{{Meter: "example.requests", Amount: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			v, err := parseStrict(events[0])
			if err != nil {
				t.Fatal(err)
			}
			v.(map[string]any)["data"].(map[string]any)["original_id"] = originalValue(t, tc)
			out, rej := c.checkUsage(info, [][]byte{canonical(t, v)})
			if tc.OK {
				if rej != nil || len(out) != 1 {
					t.Fatalf("refused: %v", rej)
				}
				return
			}
			if rej == nil || rej.Reason != reasonUsage || rej.Path != "usage[0].data.original_id" {
				t.Fatalf("rejection = %v", rej)
			}
		})
	}
}

// verifies: REQ-AUDIT-350
//
// A repair as the emitter builds it, the use of an action twenty days old, is stored by a running writer: its record and its
// usage event.
func TestTheRunningWriterStoresARepair(t *testing.T) {
	e := newEnv(t)
	e.metered()
	original := audit.NewUUIDv7(time.Now().Add(-20 * 24 * time.Hour))
	payload, uid, err := usageEmitter(t).Message(context.Background(), audit.Event{
		Action: audit.Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"},
		Status: audit.StatusSuccess, Tenant: "acme", Caller: "signer", Operation: "Sign", OriginalID: original,
		Usage: &audit.Usage{CustomerID: "cust-1", ProductID: "prod-1", Uses: []audit.Use{{Meter: meterCalls, Amount: 1}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	e.push(message{uid, payload})
	wait(t, "the repair to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })
	if n := len(usageEntries(t, e)); n != 1 {
		t.Fatalf("%d usage entries, want 1", n)
	}
}
