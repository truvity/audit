package receiverd

import (
	"encoding/json"
	"strings"
	"testing"
)

// The forms of --project and --scope are the emitter's: the same vectors hold both.
func TestNameForms(t *testing.T) {
	var f map[string]json.RawMessage
	readJSON(t, "../../../emitter/vectors/name-vectors.json", &f)
	values := func(form, list string) []string {
		var lists map[string][]json.RawMessage
		if err := json.Unmarshal(f[form], &lists); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, raw := range lists[list] {
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				var r struct {
					Repeat string `json:"$repeat"`
					Times  int    `json:"times"`
				}
				if err := json.Unmarshal(raw, &r); err != nil {
					t.Fatal(err)
				}
				s = strings.Repeat(r.Repeat, r.Times)
			}
			out = append(out, s)
		}
		if len(out) == 0 {
			t.Fatalf("no values of %s %s", form, list)
		}
		return out
	}
	for _, s := range values("product", "accept") {
		if !projectRE.MatchString(s) {
			t.Errorf("project %q refused", s)
		}
	}
	for _, s := range append(values("product", "reject_by_documents"), values("product", "reject_by_writer")...) {
		if projectRE.MatchString(s) {
			t.Errorf("project %q accepted", s)
		}
	}
	for _, s := range values("scope", "accept") {
		if !scopeRE.MatchString(s) {
			t.Errorf("scope %q refused", s)
		}
	}
	for _, s := range values("scope", "reject") {
		if scopeRE.MatchString(s) {
			t.Errorf("scope %q accepted", s)
		}
	}
}
