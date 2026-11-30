package writerd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
)

// The split of a batch over a stale holder's partial bundle when the usage log is the one that holds it, and when the first group
// carries the voids of the batch (records 0029 and 0030).

// acceptedOf is a message as a batch takes it: its record and its usage events, checked by the writer.
func acceptedOf(t *testing.T, s *Server, m message) accepted {
	t.Helper()
	d := deliveries(m)[0]
	rec, events, rej := splitPayload(m.rec, s.usage != nil)
	if rej != nil {
		t.Fatal(rej)
	}
	info, rej := s.chk.check(m.uid, d.GetEmitter(), rec)
	if rej != nil {
		t.Fatal(rej)
	}
	usage, rej := s.chk.checkUsage(info, events)
	if rej != nil {
		t.Fatal(rej)
	}
	return accepted{d: d, info: info, tenant: info.tenant, rec: rec, usage: usage}
}

// A stale holder paused after its usage bundle landed and before its audit bundle: the usage log holds its partial at a width
// that a batch of the new holder would end at, though the audit log does not. The batch steps over it in two groups.
//
// verifies: REQ-AUDIT-254
func TestABatchStepsOverAStalePartialOfTheUsageLog(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.metered()
	em := usageEmitter(t)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, longLease).holder(t)
	m1 := usageMessage(t, em, "acme", nil, twoUses()...)
	process(t, a, m1) // audit 2, usage 3

	late := []accepted{acceptedOf(t, a, usageMessage(t, em, "acme", nil, twoUses()...)), acceptedOf(t, a, usageMessage(t, em, "acme", nil, twoUses()...))}
	_, usage, err := a.sealEntries(ctx, late, batchCounts{records: 2, timeChecks: map[string]any{"run": true}}, nil, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	b := e.replica("replica-b", st, longLease).holder(t)
	if _, err := a.usage.tree.extend(ctx, a.usage.cur, usage); err != nil { // A's late usage bundle: width 3 + 4 + 1 = 8
		t.Fatal(err)
	}

	m3, m4 := usageMessage(t, em, "acme", nil, twoUses()...), usageMessage(t, em, "acme", nil, twoUses()...)
	process(t, b, m3, m4) // in one group the usage log would end at 8; in two, at 6 and 9
	wantEachEventOnce(t, e, []message{m1, m3, m4}, 2)
	for _, size := range []string{"6", "9"} {
		if _, err := os.Stat(filepath.Join(e.usageDir(), "checkpoints", size)); err != nil {
			t.Fatalf("no usage checkpoint at %s: %v", size, err)
		}
	}
	if _, err := os.Stat(filepath.Join(e.usageDir(), "checkpoints", "8")); err == nil {
		t.Fatal("a usage checkpoint at the stale width")
	}
	if seals := sealEntriesOf(logEntries(t, e.logDir())); len(seals) != 3 {
		t.Fatalf("%d seal entries in the audit log, want A's and two of B's batch", len(seals))
	}
}

// A batch that voids held events and takes two records is split over a stale partial of the audit log: the first group carries
// the refusal and the voids, in the audit log's seal entry and the usage log's, and the second only its record.
//
// verifies: REQ-AUDIT-254, REQ-AUDIT-257
func TestASplitBatchCarriesItsVoidsInItsFirstGroup(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.metered()
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	held := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	a := e.replica("replica-a", st, longLease).holder(t)
	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "audit/main/tile/entries") })
	if err := a.processBatch(ctx, deliveries(held)); !errors.As(err, new(*fatalError)) {
		t.Fatalf("A's batch = %v, want the crash between the logs", err)
	}
	e.blob.before = nil

	// The catalogue no longer takes the held message's action: when it comes again it is refused, and its events are voided.
	e.docs.cat = openCatalogue("0.0.0", "store.start")
	em := emitterOf(t, e)
	r1, r2 := newMessage(t, em, "store.start", "acme"), newMessage(t, em, "store.start", "acme")
	late := []accepted{acceptedOf(t, a, newMessage(t, em, "store.start", "acme")), acceptedOf(t, a, newMessage(t, em, "store.start", "acme"))}
	entries, _, err := a.sealEntries(ctx, late, batchCounts{records: 2, timeChecks: map[string]any{"run": true}}, nil, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	b := e.replica("replica-b", st, longLease).holder(t) // adopts A's usage entries: two held events
	if h := readState(t, e).UsageHeld; len(h) != 2 {
		t.Fatalf("B holds %v, want the two events of the crashed batch", h)
	}
	if _, err := a.audit.tree.extend(ctx, a.audit.cur, entries); err != nil { // A's late audit bundle: width 0 + 2 + 1 = 3
		t.Fatal(err)
	}

	process(t, b, held, r1, r2) // in one group the audit log would end at 3; in two, at 2 and 4
	audit := sealEntriesOf(logEntries(t, e.logDir()))
	if len(audit) != 2 || audit[0]["records"] != float64(1) || audit[0]["refused"] != float64(1) || audit[1]["records"] != float64(1) || audit[1]["refused"] != float64(0) {
		t.Fatalf("the audit log's seal entries are %v, want the refusal in the first of two groups", audit)
	}
	usage := sealEntriesOf(logEntries(t, e.usageDir()))
	if len(usage) != 2 {
		t.Fatalf("%d seal entries in the usage log, want the crashed batch's and the first group's", len(usage))
	}
	if void, _ := usage[1]["void"].([]any); len(void) != 2 || void[0] != held.uid+"/0" {
		t.Fatalf("the first group's usage seal entry is %v, want the voids", usage[1])
	}
	if h := readState(t, e).UsageHeld; len(h) != 0 {
		t.Fatalf("the state still holds %v", h)
	}
	if _, err := os.Stat(filepath.Join(e.logDir(), "checkpoints", "3")); err == nil {
		t.Fatal("an audit checkpoint at the stale width")
	}
	e.mustVerify(t)
	if _, err := verifyLog(e.usageDir(), e.key.verifier(t, usageOrigin)); err != nil {
		t.Fatalf("the usage log does not verify: %v", err)
	}
}
