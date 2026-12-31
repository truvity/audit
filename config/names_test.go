package config

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// word is a string of a vector file, or {"$repeat": "a", "times": n} for n copies.
type word string

func (w *word) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*w = word(s)
		return nil
	}
	var m struct {
		Repeat string `json:"$repeat"`
		Times  int    `json:"times"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*w = word(strings.Repeat(m.Repeat, m.Times))
	return nil
}

func emitterVectors(t *testing.T, name string, into any) {
	t.Helper()
	b, err := os.ReadFile("../emitter/vectors/" + name) //nolint:gosec // a fixed directory of the repository
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatal(err)
	}
}

func matchesAs(t *testing.T, what string, re *regexp.Regexp, words []word, want bool) {
	t.Helper()
	if len(words) == 0 {
		t.Fatalf("%s: no cases", what)
	}
	for _, w := range words {
		if re.MatchString(string(w)) != want {
			t.Errorf("%s %q: the documents take it: %v, the vectors say %v", what, w, !want, want)
		}
	}
}

// The forms the emitter holds a configuration and a table to (emitter/vectors) are the forms of the documents.
//
// verifies: REQ-AUDIT-300, REQ-AUDIT-301, REQ-AUDIT-302, REQ-AUDIT-304
func TestTheEmitterHoldsNamesToTheFormsOfTheDocuments(t *testing.T) {
	var f struct {
		Product struct {
			Accept            []word `json:"accept"`
			RejectByDocuments []word `json:"reject_by_documents"`
			RejectByWriter    []word `json:"reject_by_writer"`
		} `json:"product"`
		Scope, Action struct {
			Accept []word `json:"accept"`
			Reject []word `json:"reject"`
		}
	}
	emitterVectors(t, "name-vectors.json", &f)
	matchesAs(t, "project", segmentRE, f.Product.Accept, true)
	matchesAs(t, "project", segmentRE, f.Product.RejectByWriter, true)
	matchesAs(t, "project", segmentRE, f.Product.RejectByDocuments, false)
	matchesAs(t, "scope", segmentRE, f.Scope.Accept, true)
	matchesAs(t, "scope", segmentRE, f.Scope.Reject, false)
	matchesAs(t, "action", actionRE, f.Action.Accept, true)
	matchesAs(t, "action", actionRE, f.Action.Reject, false)

	var v struct {
		Accept []word `json:"accept"`
		Reject []word `json:"reject"`
	}
	emitterVectors(t, "semver-vectors.json", &v)
	matchesAs(t, "release", releaseRE, v.Accept, true)
	matchesAs(t, "release", releaseRE, v.Reject, false)
}

// A meter's name and unit have the form that the emitters and the writer hold them to (emitter/vectors/usage-names.json).
//
// verifies: REQ-AUDIT-297
func TestMeterNames(t *testing.T) {
	var f struct {
		Meter, Unit struct{ Accept, Refuse []string }
	}
	emitterVectors(t, "usage-names.json", &f)
	check := func(name, unit string) error {
		payload, err := json.Marshal(map[string]any{name: map[string]any{"name": name, "unit": unit, "kind": "count"}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = Decode(KindMeter, payload)
		return err
	}
	for what, c := range map[string]struct {
		accept, refuse []string
		check          func(v string) error
	}{
		"meter": {f.Meter.Accept, f.Meter.Refuse, func(v string) error { return check(v, "requests") }},
		"unit":  {f.Unit.Accept, f.Unit.Refuse, func(v string) error { return check("a", v) }},
	} {
		if len(c.accept) == 0 || len(c.refuse) == 0 {
			t.Fatalf("%s: no values", what)
		}
		for _, v := range c.accept {
			if err := c.check(v); err != nil {
				t.Errorf("%s %q is refused: %v", what, v, err)
			}
		}
		for _, v := range c.refuse {
			if c.check(v) == nil {
				t.Errorf("%s %q is accepted", what, v)
			}
		}
	}
}
