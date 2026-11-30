package writerd

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
	transportv1alpha1 "github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1"

	audit "github.com/truvity/audit/emitter"
)

// The held usage events after a crash between the two logs (audit's records 0029 and 0030): a crash part-way through the usage log,
// a lease lost between the logs, a held message refused when it comes again, the expiry of a held id, and the held path over a real
// transport.

// manyUses is n uses of the count meter, one usage event each.
func manyUses(n int) []audit.Use {
	out := make([]audit.Use, n)
	for i := range out {
		out[i] = audit.Use{Meter: meterCalls, Amount: int64(i + 1)}
	}
	return out
}

// eventIDs are the ids of the usage entries of the usage log.
func eventIDs(t *testing.T, e *env) []string {
	t.Helper()
	var out []string
	for _, ue := range usageEntries(t, e) {
		out = append(out, ue["id"].(string))
	}
	return out
}

// wantEachEventOnce checks that the usage log holds each event of the messages exactly once, and the audit log each record once.
func wantEachEventOnce(t *testing.T, e *env, ms []message, events int) {
	t.Helper()
	e.mustVerify(t)
	if _, err := verifyLog(e.usageDir(), e.key.verifier(t, usageOrigin)); err != nil {
		t.Fatalf("the usage log does not verify: %v", err)
	}
	var want []string
	for _, m := range ms {
		for i := range events {
			want = append(want, m.uid+"/"+strconv.Itoa(i))
		}
	}
	got := eventIDs(t, e)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("the usage log holds %d events, want each of %d once", len(got), len(want))
	}
	if recs := recordEntries(logEntries(t, e.logDir())); len(recs) != len(ms) {
		t.Fatalf("%d records, want %d", len(recs), len(ms))
	}
	if held := readState(t, e).UsageHeld; len(held) != 0 {
		t.Fatalf("the state still holds %d events", len(held))
	}
}

// A crash part-way through the usage log, after its first full bundle and before the rest: the next start adopts the bundle and
// holds its events, among them the first events of a message whose others were never written. The repeat stores every record,
// writes the events that are not held, and skips those that are: each event once.
//
// verifies: REQ-AUDIT-244, REQ-AUDIT-245, REQ-AUDIT-191
func TestACrashPartWayThroughTheUsageLogStoresEachEventOnce(t *testing.T) {
	e := newEnv(t)
	e.metered()
	em := usageEmitter(t)
	var ms []message
	for range 5 {
		ms = append(ms, usageMessage(t, em, "acme", nil, manyUses(60)...))
	}
	s := e.direct(t)
	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "usage/main/tile/entries/001") })
	if err := s.processBatch(context.Background(), deliveries(ms...)); !errors.As(err, new(*fatalError)) {
		t.Fatalf("the batch = %v, want a fatal error", err)
	}
	s = e.direct(t)
	if held := readState(t, e).UsageHeld; len(held) != tileWidth {
		t.Fatalf("the state holds %d events, want the %d of the first bundle", len(held), tileWidth)
	}
	process(t, s, ms...)
	wantEachEventOnce(t, e, ms, 60)
}

// A lease lost while the usage log is written: the writer checks its lease before the audit log and writes nothing to it. The
// replica that takes over adopts the usage events and holds them, and the repeat stores the record and each event once.
//
// verifies: REQ-AUDIT-260, REQ-AUDIT-245
func TestALeaseLostBetweenTheTwoLogsWritesNoAuditEntryAndTheUsageOnce(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	long := Lease{Duration: time.Minute, Renew: 10 * time.Second, Skew: time.Second}
	a := e.replica("replica-a", st, long).holder(t)
	e.blob.before = func(op, p string) error {
		if op == "create" && strings.HasPrefix(p, "usage/main/tile/0/") {
			a.lease.mu.Lock()
			a.lease.lost = true // the lease is lost while the usage log is written
			a.lease.mu.Unlock()
		}
		return nil
	}
	if err := a.processBatch(ctx, deliveries(m)); !errors.Is(err, errLeaseLost) {
		t.Fatalf("A's batch = %v, want the lost lease", err)
	}
	e.blob.before = nil
	if _, err := os.Stat(filepath.Join(e.logDir(), "tile")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("A wrote to the audit log after it lost its lease: %v", err)
	}

	st.expire(t)
	b := e.replica("replica-b", st, long).holder(t)
	if held := readState(t, e).UsageHeld; len(held) != 2 {
		t.Fatalf("B holds %v, want the two events A wrote", held)
	}
	process(t, b, m)
	wantEachEventOnce(t, e, []message{m}, 2)
}

// A held message that is refused when it comes again, here because the catalogue no longer has its action, will never have its
// record. Its held events are voided in the usage log's next seal entry, and the state forgets them in the same put.
//
// verifies: REQ-AUDIT-257
func TestAHeldMessageRefusedWhenItComesAgainIsVoided(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	s := e.direct(t)
	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "audit/main/tile/entries") })
	if err := s.processBatch(context.Background(), deliveries(m)); !errors.As(err, new(*fatalError)) {
		t.Fatalf("the batch = %v, want a fatal error", err)
	}

	e.docs.cat = openCatalogue("0.0.0", "store.start")
	s = e.direct(t)
	process(t, s, m)
	reports, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if len(reports) != 1 || len(recordEntries(logEntries(t, e.logDir()))) != 0 {
		t.Fatal("the message was not refused")
	}
	seals := sealEntriesOf(logEntries(t, e.usageDir()))
	if len(seals) != 2 {
		t.Fatalf("%d seal entries in the usage log, want the crashed batch's and the void's", len(seals))
	}
	void, _ := seals[1]["void"].([]any)
	if len(void) != 2 || void[0] != m.uid+"/0" || void[1] != m.uid+"/1" || seals[1]["records"] != float64(0) {
		t.Fatalf("the void seal entry is %v", seals[1])
	}
	if _, has := seals[0]["void"]; has {
		t.Fatal("a seal entry without a void names one")
	}
	if held := readState(t, e).UsageHeld; len(held) != 0 {
		t.Fatalf("the state still holds %v", held)
	}
	if _, err := verifyLog(e.usageDir(), e.key.verifier(t, usageOrigin)); err != nil {
		t.Fatalf("the usage log does not verify: %v", err)
	}
}

// A held id is forgotten with the window of the hot ids, on a trusted clock only; the ids of a stored or voided message are done at
// once; a list holds an id once.
//
// verifies: REQ-AUDIT-245
func TestAHeldIDIsForgottenWithTheWindowOfTheHotIDs(t *testing.T) {
	now := time.Now()
	old := uuidAt(t, now.Add(-15*24*time.Hour))
	fresh := uuidAt(t, now)
	stored := uuidAt(t, now.Add(-time.Hour))
	prev := []string{old + "/0", fresh + "/0", stored + "/0", stored + "/1"}
	nowMS := now.UnixMilli()

	got := heldAfter(prev, []string{fresh + "/0", fresh + "/1"}, map[string]bool{stored: true}, cutoffMS(nowMS, nowMS, true))
	if !slices.Equal(got, []string{fresh + "/0", fresh + "/1"}) {
		t.Fatalf("on a trusted clock: %v", got)
	}
	got = heldAfter(prev, nil, nil, cutoffMS(nowMS, nowMS, false))
	if !slices.Equal(got, prev) {
		t.Fatalf("on a clock that is not trusted nothing is forgotten: %v", got)
	}
	if cutoffMS(nowMS, nowMS, false) != math.MinInt64 {
		t.Fatal("the cutoff of a clock that is not trusted")
	}
}

// uuidAt is a UUIDv7 of the time.
func uuidAt(t *testing.T, at time.Time) string {
	t.Helper()
	return audit.NewUUIDv7(at)
}

// The held path over atoom's transport/sqs: a crash between the two logs, then a new instance of the driver delivers the message
// again after its visibility timeout, and the writer stores the record and each event once.
//
// verifies: REQ-AUDIT-014, REQ-AUDIT-245
func TestAHeldMessageOverSQSIsStoredOnce(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	q := &memQueue{}
	open := func() driver {
		d, err := sqsDriver(q)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	first := open()
	if _, err := first.Emit(context.Background(), connect.NewRequest(&transportv1alpha1.EmitRequest{
		Message: &transportv1alpha1.Message{Id: m.uid, Payload: m.rec},
	})); err != nil {
		t.Fatal(err)
	}
	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "audit/main/tile/entries") })
	cfg := e.cfg
	cfg.Transport = clientOf(t, first)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Run(context.Background()); !errors.As(err, new(*fatalError)) {
		t.Fatalf("Run = %v, want a fatal error", err)
	}
	acks := &seenAcks{Transport: clientOf(t, open())}
	runUntil(t, e, acks, "the repeat to be acknowledged", func() bool { return acks.count() >= 1 })
	wantEachEventOnce(t, e, []message{m}, 2)
}

// A start that adopts a record clears the events an earlier start held for it: a crash between the logs holds the events, the
// repeat writes the record and crashes before the state, and the next start adopts the record and drops the held ids with it.
//
// verifies: REQ-AUDIT-259
func TestAStartThatAdoptsARecordClearsItsHeldEvents(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	s := e.direct(t)
	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "audit/main/tile/entries") })
	if err := s.processBatch(context.Background(), deliveries(m)); !errors.As(err, new(*fatalError)) {
		t.Fatalf("the first batch = %v, want a fatal error", err)
	}
	s = e.direct(t)
	if held := readState(t, e).UsageHeld; len(held) != 2 {
		t.Fatalf("the state holds %v, want the two events", held)
	}
	e.blob.before = crashOnce(func(op, p string) bool { return op == "put" && strings.HasSuffix(p, "writer-state") })
	if err := s.processBatch(context.Background(), deliveries(m)); !errors.As(err, new(*fatalError)) {
		t.Fatalf("the repeat = %v, want a fatal error", err)
	}
	if held := readState(t, e).UsageHeld; len(held) != 2 {
		t.Fatal("the state moved without its put")
	}
	s = e.direct(t)
	if held := readState(t, e).UsageHeld; len(held) != 0 {
		t.Fatalf("the start that adopted the record still holds %v", held)
	}
	process(t, s, m) // delivered once more: a repeat
	wantEachEventOnce(t, e, []message{m}, 2)
}
