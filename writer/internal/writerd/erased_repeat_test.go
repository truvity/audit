package writerd

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

func quarantined(t *testing.T, e *env) int {
	t.Helper()
	reports, err := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(reports)
}

// A record that is stored already is a repeat when it comes again after its tenant's keys are erased, not a refusal, and the usage
// events it still owes are published: both in the second sort of a batch and in a later delivery.
//
// verifies: REQ-AUDIT-295
func TestAStoredRecordOfAnErasedTenantIsARepeat(t *testing.T) {
	e := newEnv(t)
	e.metered()
	st := e.streaming()
	st.failOn = 1
	s := e.direct(t)
	em := usageEmitter(t)
	stored := usageMessage(t, em, "gone", nil, audit.Use{Meter: meterCalls, Amount: 1})
	if err := s.processBatch(context.Background(), deliveries(stored)); err == nil {
		t.Fatal("the publication did not fail")
	}
	e.key.erase("gone")
	late := usageMessage(t, em, "gone", nil, audit.Use{Meter: meterCalls, Amount: 1})
	// The first sort does not know of the erasure; the Seal of the late message tells it.
	process(t, s, stored, late)

	if got := recordUIDs(logEntries(t, e.logDir())); !slices.Equal(got, []string{stored.uid}) {
		t.Fatalf("records = %v, want the stored one alone", got)
	}
	if got, want := st.ids(), idsOf(stored, 1); !slices.Equal(got, want) {
		t.Errorf("published %v, want the owed %v", got, want)
	}
	if n := quarantined(t, e); n != 1 {
		t.Errorf("%d reports, want the late message's alone", n)
	}
	process(t, s, stored)
	if n := quarantined(t, e); n != 1 {
		t.Errorf("%d reports after a new delivery of the stored message", n)
	}
}

// A batch that is sealed in two groups and learns of the erasure at the second does not refuse what the first group stored.
//
// verifies: REQ-AUDIT-295
func TestTheSecondSortDoesNotRefuseWhatTheFirstGroupStored(t *testing.T) {
	s := newStaleSetup(t, 4)
	s.late()
	em := emitterOf(t, s.e)
	ms := []message{newMessage(t, em, "key.sign", "gone"), newMessage(t, em, "key.sign", "gone")}
	calls := 0
	s.e.key.onSeal = func(c sealCall) {
		if c.tenant == "gone" && c.kind == SealKind {
			if calls++; calls == 2 {
				s.e.key.erase("gone")
			}
		}
	}
	// The second sort has no record left, and its seal entry alone would end at the stale width: the batch is given back, as any
	// such batch is, and comes again with what arrived since.
	if err := s.b.processBatch(context.Background(), deliveries(ms...)); err == nil {
		t.Fatal("the batch was not given back")
	}
	if n := quarantined(t, s.e); n != 1 {
		t.Errorf("%d reports after the second sort, want the second message's alone", n)
	}
	process(t, s.b, ms[0], ms[1], newMessage(t, em, "key.sign", "acme"))

	got := recordUIDs(logEntries(t, s.e.logDir()))
	if !slices.Contains(got, ms[0].uid) || slices.Contains(got, ms[1].uid) {
		t.Fatalf("records = %v, want the first of %s and %s alone", got, ms[0].uid, ms[1].uid)
	}
	if n := quarantined(t, s.e); n != 1 {
		t.Errorf("%d reports, want the second message's alone", n)
	}
}
