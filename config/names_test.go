package config

import (
	"encoding/json"
	"os"
	"testing"
)

// A meter's name and unit have the form that the emitters and the writer hold them to (emitter/vectors/usage-names.json).
//
// verifies: REQ-AUDIT-297
func TestMeterNames(t *testing.T) {
	b, err := os.ReadFile("../emitter/vectors/usage-names.json")
	if err != nil {
		t.Fatal(err)
	}
	type values struct{ Accept, Refuse []string }
	var f struct{ Meter, Unit values }
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	check := func(name, unit string) error {
		payload, err := json.Marshal(map[string]any{name: map[string]any{"name": name, "unit": unit, "kind": "count"}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = Decode(KindMeter, payload)
		return err
	}
	for what, c := range map[string]struct {
		values
		check func(v string) error
	}{
		"meter": {f.Meter, func(v string) error { return check(v, "requests") }},
		"unit":  {f.Unit, func(v string) error { return check("a", v) }},
	} {
		if len(c.Accept) == 0 || len(c.Refuse) == 0 {
			t.Fatalf("%s: no values", what)
		}
		for _, v := range c.Accept {
			if err := c.check(v); err != nil {
				t.Errorf("%s %q is refused: %v", what, v, err)
			}
		}
		for _, v := range c.Refuse {
			if c.check(v) == nil {
				t.Errorf("%s %q is accepted", what, v)
			}
		}
	}
}
