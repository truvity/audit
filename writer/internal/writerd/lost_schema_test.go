package writerd

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// The shared cases of lost, which the Go emitter and the Rust crate pass too.
const lostVectors = "../../../emitter/vectors/lost-vectors.json"

// declaredLost is the declaration of lost in the example product objects.
var declaredLost = regexp.MustCompile(`,?"lost":\{"\$ref":"defs.schema.json#/\$defs/lost"\}`)

// verifies: REQ-AUDIT-399
//
// The writer takes a record that carries lost against a catalogue whose closed product objects do not name it, and refuses a
// malformed one at the member.
func TestTheWriterTakesTheLostThatNoSchemaNames(t *testing.T) {
	files := exampleFiles(t)
	for name, text := range files {
		if name != audit.DefsName {
			files[name] = declaredLost.ReplaceAllString(text, "")
		}
	}
	s, err := audit.ParseSchemas(files)
	if err != nil {
		t.Fatal(err)
	}
	c := exampleChecker(t)
	c.schemas = s
	b, err := os.ReadFile(lostVectors)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Name string          `json:"name"`
			Lost json.RawMessage `json:"lost"`
			OK   bool            `json:"ok"`
			At   string          `json:"at"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	base := exampleOf(t, exampleWithObject)
	if s := files[base.Action+".schema.json"]; declaredLost.MatchString(s) {
		t.Fatalf("the document still names lost: %s", s)
	}
	for _, tc := range f.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			v, err := parseStrict([]byte(base.Expected))
			if err != nil {
				t.Fatal(err)
			}
			value, err := parseStrict(tc.Lost)
			if err != nil {
				t.Fatal(err)
			}
			v.(map[string]any)["unmapped"].(map[string]any)["example"].(map[string]any)["lost"] = value
			_, rej := c.check(base.UID, base.Actor, canonical(t, v))
			switch {
			case tc.OK && rej != nil:
				t.Fatalf("refused: %v", rej)
			case !tc.OK && (rej == nil || rej.Reason != reasonSchema || rej.Path != "unmapped.example.lost"+tc.At):
				t.Fatalf("rejection = %v", rej)
			}
		})
	}
}
