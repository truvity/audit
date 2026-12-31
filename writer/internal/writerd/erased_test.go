package writerd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// Messages of a tenant whose evidence keys are erased can never be sealed. They are refused, with a report that holds their digest and no
// content, and the messages of other tenants in the same batch are stored, with their usage. A message that is refused for another reason
// keeps that reason, and its content is not kept either.
//
// verifies: REQ-AUDIT-295
func TestMessagesOfAnErasedTenantDoNotStopTheLog(t *testing.T) {
	e := newEnv(t)
	e.metered()
	em := usageEmitter(t)
	s := e.direct(t)
	e.key.erase("gone")
	late, kept := usageMessage(t, em, "gone", nil, audit.Use{Meter: meterCalls, Amount: 1}), usageMessage(t, em, "acme", nil, audit.Use{Meter: meterCalls, Amount: 1})
	spoiled := usageMessage(t, em, "gone", nil, audit.Use{Meter: meterCalls, Amount: 1})
	spoiled = withRecord(t, spoiled, func(r map[string]any) { r["metadata"].(map[string]any)["event_code"] = "example.not.there" })
	process(t, s, late, kept, spoiled)

	es := logEntries(t, e.logDir())
	if got := recordUIDs(es); !slices.Equal(got, []string{kept.uid}) {
		t.Fatalf("records = %v, want the one of the other tenant", got)
	}
	if us := usageEntries(t, e); len(us) != 1 {
		t.Fatalf("%d usage entries, want the one of the other tenant", len(us))
	}
	seals := sealEntriesOf(es)
	if got := refusalReasons(t, seals[0]); len(seals) != 1 || got[reasonErased] != 1 || got[reasonAction] != 1 {
		t.Fatalf("the seal entries %v", seals)
	}
	reports, err := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if err != nil || len(reports) != 2 {
		t.Fatalf("quarantine objects = %v (%v), want 2", reports, err)
	}
	for _, p := range reports {
		b, err := os.ReadFile(p) //nolint:gosec // an object of the test's own directory
		if err != nil {
			t.Fatal(err)
		}
		v, err := parseStrict(b)
		if err != nil {
			t.Fatal(err)
		}
		rep := v.(map[string]any)
		if rep["content"] != "erased" || rep["sealed"] != nil || rep["parts"] != nil || rep["tenant"] != "gone" || rep["sha384"] == nil {
			t.Errorf("report = %v", rep)
		}
	}
	if n := e.tr.ackedCount(); n != 3 {
		t.Fatalf("%d acknowledged, want 3", n)
	}
	// The next message of the tenant is refused with no question to the seal host.
	before := len(e.key.sealCalls())
	process(t, s, usageMessage(t, em, "gone", nil, audit.Use{Meter: meterCalls, Amount: 1}))
	if n := len(e.key.sealCalls()); n != before {
		t.Errorf("%d calls of Seal for a tenant that is known to be erased", n-before)
	}
	e.mustVerify(t)
}
