package writerd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// vectorWord is a string of a vector file, or {"$repeat": "a", "times": n} for n copies.
type vectorWord string

func (w *vectorWord) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*w = vectorWord(s)
		return nil
	}
	var m struct {
		Repeat string `json:"$repeat"`
		Times  int    `json:"times"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*w = vectorWord(strings.Repeat(m.Repeat, m.Times))
	return nil
}

// The forms the emitter holds a product and a tenant to (emitter/vectors/name-vectors.json) are the writer's own.
//
// verifies: REQ-AUDIT-301, REQ-AUDIT-305
func TestTheEmitterHoldsNamesToTheFormsOfTheWriter(t *testing.T) {
	var f struct {
		Product struct {
			Accept         []vectorWord `json:"accept"`
			RejectByWriter []vectorWord `json:"reject_by_writer"`
		} `json:"product"`
		Tenant struct {
			Accept []vectorWord `json:"accept"`
			Reject []vectorWord `json:"reject"`
		} `json:"tenant"`
	}
	b, err := os.ReadFile("../../../emitter/vectors/name-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Product.Accept) == 0 || len(f.Product.RejectByWriter) == 0 || len(f.Tenant.Accept) == 0 || len(f.Tenant.Reject) == 0 {
		t.Fatal("the vector file lost its cases")
	}
	for _, w := range f.Product.Accept {
		if !validName(string(w)) {
			t.Errorf("project %q refused by the writer", w)
		}
	}
	for _, w := range f.Product.RejectByWriter {
		if validName(string(w)) {
			t.Errorf("project %q taken by the writer", w)
		}
	}
	// An empty tenant is a record without tenant_uid: the operator's own.
	for _, w := range f.Tenant.Accept {
		if w != "" && !tenantID(string(w)) {
			t.Errorf("tenant %q refused by the writer", w)
		}
	}
	for _, w := range f.Tenant.Reject {
		if tenantID(string(w)) {
			t.Errorf("tenant %q taken by the writer", w)
		}
	}
}
