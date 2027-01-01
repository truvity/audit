package writerd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The shared vectors of caller_lost (record 0052), which the Go emitter and the Rust crate pass too.
const callerLostVectors = "../../../emitter/vectors/caller-lost-vectors.json"

// verifies: REQ-AUDIT-365
//
// The writer takes a record that carries a well-formed caller_lost against a catalogue whose closed product object does not
// name the member, which is every catalogue made before record 0052, and refuses any other value at the member.
func TestTheWriterTakesAWellFormedCallerLost(t *testing.T) {
	b, err := os.ReadFile(callerLostVectors)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Name       string          `json:"name"`
			CallerLost json.RawMessage `json:"caller_lost"`
			OK         bool            `json:"ok"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	c := exampleChecker(t)
	for _, base := range []exampleCase{exampleOf(t, exampleMinimal), exampleOf(t, exampleWithObject)} {
		// The test proves something only against a closed schema that does not name the member.
		if s := exampleProductObjects[base.Action]; !strings.Contains(s, `"additionalProperties":false`) || strings.Contains(s, "caller_lost") {
			t.Fatalf("the product object of %s is not closed without caller_lost: %s", base.Action, s)
		}
		for _, tc := range f.Cases {
			if strings.Contains(tc.Name, "above 2^53-1") {
				continue // the canonical form of a record cannot hold the number: such a record is refused before this check
			}
			t.Run(base.Name+"/"+tc.Name, func(t *testing.T) {
				v, err := parseStrict([]byte(base.Expected))
				if err != nil {
					t.Fatal(err)
				}
				r := v.(map[string]any)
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
				value, err := parseStrict(tc.CallerLost)
				if err != nil {
					t.Fatal(err)
				}
				object["caller_lost"] = value
				_, rej := c.check(base.UID, base.Actor, canonical(t, v))
				if tc.OK {
					if rej != nil {
						t.Fatalf("refused: %v", rej)
					}
					return
				}
				if rej == nil || rej.Reason != reasonSchema || rej.Path != "unmapped.example.caller_lost" {
					t.Fatalf("rejection = %v", rej)
				}
			})
		}
	}
}
