package writerd

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The tenant of a refused record is read from a record that does not parse as one too: as far as the JSON goes, when every tenant
// id found in it is the same.
//
// verifies: REQ-AUDIT-295
func TestTheTenantOfARecordThatDoesNotParse(t *testing.T) {
	for name, tc := range map[string]struct{ rec, want string }{
		"a record":                         {`{"metadata":{"tenant_uid":"acme"}}`, "acme"},
		"a float":                          {`{"a":1.5,"metadata":{"tenant_uid":"acme"}}`, "acme"},
		"a duplicate key":                  {`{"metadata":{"tenant_uid":"acme"},"x":1,"x":2}`, "acme"},
		"the same tenant twice":            {`{"metadata":{"tenant_uid":"acme","tenant_uid":"acme"}}`, "acme"},
		"data after the record":            {`{"metadata":{"tenant_uid":"acme"}}{"metadata":{"tenant_uid":"other"}}`, "acme"},
		"a break after the member":         {`{"metadata":{"tenant_uid":"acme"},"x":`, "acme"},
		"a list before the member":         {`{"x":[{"metadata":{"tenant_uid":"other"}}],"metadata":{"a":{"tenant_uid":"other"},"tenant_uid":"acme"},"y":1.5}`, "acme"},
		"two tenants":                      {`{"metadata":{"tenant_uid":"acme","tenant_uid":"other"}}`, ""},
		"two metadata objects":             {`{"metadata":{"tenant_uid":"acme"},"metadata":{"tenant_uid":"other"}}`, ""},
		"a break before the member":        {`{"x":],"metadata":{"tenant_uid":"acme"}}`, ""},
		"not a tenant id":                  {`{"metadata":{"tenant_uid":"A B"},"x":1.5}`, ""},
		"a value that is no string":        {`{"metadata":{"tenant_uid":{"tenant_uid":"acme"}},"x":1.5}`, ""},
		"a name that reads as the member":  {`{"metadata":{"x":"tenant_uid","y":"acme"},"z":1.5}`, ""},
		"an envelope that does not split":  {"\x01\x00", ""},
		"a list for the record":            {`[{"metadata":{"tenant_uid":"acme"}}]`, ""},
		"nothing":                          {``, ""},
	} {
		if got := recordTenant([]byte(tc.rec)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// A refused record of an erased tenant that does not parse is not kept, also when its own Seal is the first that the seal host
// answers with `erased`, and the batch goes on.
//
// verifies: REQ-AUDIT-295
func TestARecordThatDoesNotParseOfAnErasedTenantIsNotKept(t *testing.T) {
	for name, change := range map[string][2]string{
		"a duplicate key": {`"tenant_uid":"gone"`, `"tenant_uid":"gone","tenant_uid":"gone"`},
		"a float":         {`"tenant_uid":"gone"`, `"tenant_uid":"gone","n":1.5`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			em := emitterOf(t, e)
			s := e.direct(t)
			e.key.erase("gone")
			bad := newMessage(t, em, "key.sign", "gone")
			bad.rec = bytes.Replace(bad.rec, []byte(change[0]), []byte(change[1]), 1)
			good := newMessage(t, em, "key.sign", "acme")
			process(t, s, bad, good)

			if got := recordUIDs(logEntries(t, e.logDir())); !slices.Equal(got, []string{good.uid}) {
				t.Fatalf("records = %v, want the one of the other tenant", got)
			}
			reports, err := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
			if err != nil || len(reports) != 1 {
				t.Fatalf("quarantine objects = %v (%v), want 1", reports, err)
			}
			b, err := os.ReadFile(reports[0])
			if err != nil {
				t.Fatal(err)
			}
			v, err := parseStrict(b)
			if err != nil {
				t.Fatal(err)
			}
			if rep := v.(map[string]any); rep["content"] != "erased" || rep["sealed"] != nil || rep["tenant"] != "gone" {
				t.Errorf("report = %v", rep)
			}
			if n := e.tr.ackedCount(); n != 2 {
				t.Errorf("%d acknowledged, want 2", n)
			}
		})
	}
}
