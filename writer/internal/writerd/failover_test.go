package writerd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
)

// The failover of the lease when a stale holder is slow: a write it began before the takeover that lands after it, the reply of a
// renewal that is lost, and a holder whose wall clock is wrong (audit's record 0020; docs/reference/writer-state.md).

// longLease is a lease that a test never waits out on a real clock.
var longLease = Lease{Duration: time.Minute, Renew: 10 * time.Second, Skew: time.Second}

// staleSetup is a log in which A held the lease and sealed one record (size 2), then began a batch of the given number of records
// and paused before its bundle reached the blob, and B took the lease over and sealed one record (size 4). late lands A's paused
// batch: its bundle and tiles of width 2 + records + 1.
type staleSetup struct {
	e    *env
	st   *leaseStore
	a, b *Server
	late func()
}

func newStaleSetup(t *testing.T, records int) *staleSetup {
	t.Helper()
	ctx := context.Background()
	e := newEnv(t)
	em := emitterOf(t, e)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, longLease).holder(t)
	process(t, a, newMessage(t, em, "key.sign", "acme"))
	var acc []accepted
	for range records {
		m := newMessage(t, em, "key.sign", "acme")
		info, rej := a.chk.check(m.uid, "key@"+testScope, m.rec)
		if rej != nil {
			t.Fatal(rej)
		}
		acc = append(acc, accepted{d: deliveries(m)[0], info: info, tenant: info.tenant, rec: m.rec})
	}
	entries, _, err := a.sealEntries(ctx, acc, batchCounts{records: records, timeChecks: map[string]any{"run": true}}, nil, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	b := e.replica("replica-b", st, longLease).holder(t)
	process(t, b, newMessage(t, em, "key.sign", "acme"))
	cur := a.audit.cur
	return &staleSetup{e: e, st: st, a: a, b: b, late: func() {
		t.Helper()
		if _, err := a.audit.tree.extend(ctx, cur, entries); err != nil {
			t.Fatalf("A's late create: %v", err)
		}
	}}
}

// A late partial bundle of a stale holder beyond the log does not continue it: a new holder skips its width at its start, and
// the log goes on.
//
// verifies: REQ-AUDIT-254
func TestAStalePartialBundleBeyondTheLogIsSkippedAtTheStart(t *testing.T) {
	ctx := context.Background()
	s := newStaleSetup(t, 3)
	s.late() // tile/entries/000.p/6, beyond B's size 4
	late, err := os.ReadFile(filepath.Join(s.e.logDir(), "tile", "entries", "000.p", "6"))
	if err != nil {
		t.Fatal(err)
	}

	c := s.e.replica("replica-c", s.st, longLease).holder(t)
	em := emitterOf(t, s.e)
	ms := []message{newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "acme")}
	process(t, c, ms...) // to size 7
	s.e.mustVerify(t)
	recs := recordEntries(logEntries(t, s.e.logDir()))
	if len(recs) != 4 || recs[2]["metadata"].(map[string]any)["uid"] != ms[0].uid {
		t.Fatalf("%d record entries; want A's first, B's and C's two", len(recs))
	}
	if have, _ := os.ReadFile(filepath.Join(s.e.logDir(), "tile", "entries", "000.p", "6")); string(have) != string(late) {
		t.Fatal("the stale partial bundle changed")
	}
	_ = ctx
}

// A batch that would end at the width of a stale holder's partial bundle steps over it in two groups, each with its seal entry.
// A batch that cannot (one record) is given back, plainly, and the log is unchanged; with one more message it goes on.
//
// verifies: REQ-AUDIT-254
func TestABatchStepsOverTheWidthOfAStalePartialBundle(t *testing.T) {
	ctx := context.Background()
	t.Run("split", func(t *testing.T) {
		s := newStaleSetup(t, 4)
		s.late() // width 7
		em := emitterOf(t, s.e)
		ms := []message{newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "acme")}
		process(t, s.b, ms...) // 4 -> 6 -> 8, not 7
		s.e.mustVerify(t)
		for _, size := range []string{"6", "8"} {
			if _, err := os.Stat(filepath.Join(s.e.logDir(), "checkpoints", size)); err != nil {
				t.Fatalf("no checkpoint at %s: %v", size, err)
			}
		}
		if _, err := os.Stat(filepath.Join(s.e.logDir(), "checkpoints", "7")); err == nil {
			t.Fatal("a checkpoint at the stale width")
		}
		seals := sealEntries(logEntries(t, s.e.logDir()))
		if len(seals) != 4 || seals[2]["records"].(float64) != 1 || seals[3]["records"].(float64) != 1 {
			t.Fatalf("the batch is not sealed in two groups of one record: %v", seals)
		}
	})
	t.Run("held", func(t *testing.T) {
		s := newStaleSetup(t, 3)
		s.late() // width 6
		em := emitterOf(t, s.e)
		before, acked := snapshot(t, s.e.root), s.e.tr.ackedCount()
		err := s.b.processBatch(ctx, deliveries(newMessage(t, em, "key.sign", "acme")))
		if err == nil || errors.As(err, new(*fatalError)) || errors.Is(err, ErrFence) {
			t.Fatalf("a batch of one record that ends at the stale width = %v, want it given back", err)
		}
		if len(snapshot(t, s.e.root)) != len(before) || s.e.tr.ackedCount() != acked {
			t.Fatal("a batch given back wrote or acknowledged")
		}
		process(t, s.b, newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "acme")) // to 7
		s.e.mustVerify(t)
	})
}

// A stale holder's full bundle at the log's next index cannot be stepped over: the log stops, and the error names the path and
// says to start a new log. So does a new holder's start.
//
// verifies: REQ-AUDIT-255
func TestAStaleFullBundleStopsTheLogAndSaysSo(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	em := emitterOf(t, e)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, longLease).holder(t)
	var first []message
	for range 251 {
		first = append(first, newMessage(t, em, "key.sign", "acme"))
	}
	process(t, a, first...) // size 252
	var acc []accepted
	for range 4 {
		m := newMessage(t, em, "key.sign", "acme")
		info, rej := a.chk.check(m.uid, "key@"+testScope, m.rec)
		if rej != nil {
			t.Fatal(rej)
		}
		acc = append(acc, accepted{d: deliveries(m)[0], info: info, tenant: info.tenant, rec: m.rec})
	}
	entries, _, err := a.sealEntries(ctx, acc, batchCounts{records: 4, timeChecks: map[string]any{"run": true}}, nil, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	b := e.replica("replica-b", st, longLease).holder(t)
	process(t, b, newMessage(t, em, "key.sign", "acme"))                      // size 254
	if _, err := a.audit.tree.extend(ctx, a.audit.cur, entries); err != nil { // A's late batch to 257: the full bundle 000
		t.Fatalf("A's late create: %v", err)
	}

	err = b.processBatch(ctx, deliveries(newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "acme")))
	if !errors.Is(err, ErrStaleBundle) || !errors.Is(err, ErrFence) || !strings.Contains(err.Error(), "audit/main/tile/entries/000") ||
		!strings.Contains(err.Error(), "start a new log") {
		t.Fatalf("B's batch over the stale full bundle = %v, want ErrStaleBundle naming the path", err)
	}
	c := e.replica("replica-c", st, longLease)
	s, err := New(c.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if s.epoch, err = s.lease.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.recover(ctx); !errors.Is(err, ErrStaleBundle) || !strings.Contains(err.Error(), "tile/entries/000") {
		t.Fatalf("a new holder's start = %v, want ErrStaleBundle naming the path", err)
	}
}

// Every blob write of the holder carries its stop point as its deadline, so a write that waits past it is never sent and the blob
// is unchanged.
//
// verifies: REQ-AUDIT-251
func TestAWriteDelayedPastTheStopPointIsNeverSent(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	r := e.replica("replica-a", newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT), testLease)
	a := r.holder(t)
	began := time.Now()
	process(t, a, newMessage(t, em, "key.sign", "acme"))
	r.blob.mu.Lock()
	for _, dl := range r.blob.deadlines {
		if dl.IsZero() || dl.After(began.Add(2*testLease.Duration/3+time.Second)) {
			r.blob.mu.Unlock()
			t.Fatalf("a create of the holder has the deadline %v, want its stop point", dl)
		}
	}
	r.blob.mu.Unlock()

	before := snapshot(t, e.root)
	r.blob.delay.Store(int64(testLease.Duration))
	err := a.processBatch(context.Background(), deliveries(newMessage(t, em, "key.sign", "acme")))
	if connect.CodeOf(err) != connect.CodeDeadlineExceeded {
		t.Fatalf("a create held past the stop point = %v, want its deadline", err)
	}
	if after := snapshot(t, e.root); len(after) != len(before) {
		t.Fatalf("%d objects before and %d after: a write was sent past the stop point", len(before), len(after))
	}
}

// A takeover names the new epoch in the state at once, before the new holder writes anything else, on an empty log too.
//
// verifies: REQ-AUDIT-252
func TestATakeoverNamesItsEpochInTheStateAtOnce(t *testing.T) {
	e := newEnv(t)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, longLease).holder(t)
	if got := stateEpoch(t, e); got != a.epoch || got != 1 {
		t.Fatalf("the state of an empty log names epoch %d, want 1", got)
	}
	b := e.replica("replica-b", st, longLease).holder(t)
	if got := stateEpoch(t, e); got != b.epoch || got <= 1 {
		t.Fatalf("after the takeover the state names epoch %d, want B's %d", got, b.epoch)
	}
	if _, err := os.Stat(filepath.Join(e.logDir(), "checkpoint")); err == nil {
		t.Fatal("the takeover wrote a checkpoint of an empty log")
	}
}

// A renewal whose write landed and whose reply was lost: the next renewal finds the version moved, reads the item, finds its own
// owner id and takes the version. The holder keeps the lease and goes on. A take whose reply was lost is taken back at once.
//
// verifies: REQ-AUDIT-253
func TestALostReplyOfTheHoldersOwnWriteDoesNotLoseTheLease(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, testLease)
	a.store.loseReply.Store(1) // the reply of the write that takes the lease
	started := time.Now()
	a.start(t)
	wait(t, "A to hold the lease", func() bool { o, _ := a.tr.times(); return len(o) == 1 })
	if d := time.Since(started); d >= testLease.Duration+testLease.Skew {
		t.Fatalf("A took its own lease back after %s, not at once", d)
	}

	a.store.loseReply.Store(1) // the reply of a renewal
	_, v0 := st.lease(t)
	wait(t, "two more renewals", func() bool { _, v := st.lease(t); return v >= v0+2 })
	if _, c := a.tr.times(); len(c) != 0 {
		t.Fatal("A closed its stream: it took the lost reply for a lost lease")
	}
	m := newMessage(t, em, "key.sign", "acme")
	e.push(m)
	wait(t, "the batch", func() bool { return e.tr.ackedCount() == 1 })
	if tk := st.takeoverList(); len(tk) != 0 {
		t.Fatalf("takeovers %+v", tk)
	}
	// The take made version 1 and lost its reply; taking it back made version 2, the epoch. The renewals left the epoch alone.
	if seals := sealEntries(logEntries(t, e.logDir())); epochOf(seals[0]) != 2 {
		t.Fatalf("the seal entry names epoch %d, want 2", epochOf(seals[0]))
	}
}

// A renewal whose write landed with its reply lost, followed by renewals that the store refuses (the version moved) while the item
// cannot be read: nobody can say whose write moved it, and the holder does not take it for another replica's. It keeps its stream and
// its lease, takes its own version when the item can be read again, and renews on it. (A store that makes a write and answers
// unavailable is what store/dynamodb does, atoom 0.21.0, for a write whose outcome it does not know.)
//
// verifies: REQ-AUDIT-253
func TestARefusedRenewalWhoseItemCannotBeReadDoesNotLoseTheLease(t *testing.T) {
	e := newEnv(t)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, Lease{Duration: 3 * time.Second, Renew: 100 * time.Millisecond, Skew: 100 * time.Millisecond})
	a.start(t)
	wait(t, "A to hold the lease", func() bool { o, _ := a.tr.times(); return len(o) == 1 })
	// A first batch, so that the stream is open and its close is seen.
	e.push(newMessage(t, emitterOf(t, e), "key.sign", "acme"))
	wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 1 })
	_, v0 := st.lease(t)

	a.store.cutGet.Store(true)
	a.store.loseReply.Store(1) // the next renewal lands and answers unavailable; the ones after it are refused, the version having moved
	wait(t, "the renewal that lands", func() bool { _, v := st.lease(t); return v > v0 })
	time.Sleep(600 * time.Millisecond) // several renewals are refused while the item cannot be read
	if _, c := a.tr.times(); len(c) != 0 {
		t.Fatal("A closed its stream: it took a refused renewal for another replica's write")
	}

	a.store.cutGet.Store(false)
	_, v1 := st.lease(t)
	wait(t, "A to take its own version and renew on it", func() bool { _, v := st.lease(t); return v >= v1+2 })
	if _, c := a.tr.times(); len(c) != 0 {
		t.Fatal("A closed its stream")
	}
	if tk := st.takeoverList(); len(tk) != 0 {
		t.Fatalf("takeovers %+v", tk)
	}
}

// The standby decides by its own clock that does not step: a holder whose wall clock is an hour ahead (an expiry far in the
// future) is taken over once its version has not changed for the lease and the margin, and one whose clock is an hour behind (an
// expiry already past) is not taken over while it renews.
//
// verifies: REQ-AUDIT-256
func TestTheTakeoverReadsNoClockOfTheHolder(t *testing.T) {
	for name, off := range map[string]time.Duration{"ahead": time.Hour, "behind": -time.Hour} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
			a := e.replica("replica-a", st, testLease)
			a.cfg.Now = func() time.Time { return time.Now().Add(off) }
			b := e.replica("replica-b", st, testLease)
			ra := a.start(t)
			wait(t, "A to hold the lease", func() bool { o, _ := a.tr.times(); return len(o) == 1 })
			b.start(t)
			time.Sleep(3 * testLease.Duration)
			if o, _ := b.tr.times(); len(o) != 0 || len(st.takeoverList()) != 0 {
				t.Fatal("B took the lease of a holder that renews")
			}
			if err := ra.stop(t); err != nil {
				t.Fatal(err)
			}
			wait(t, "B to take over", func() bool { return len(st.takeoverList()) == 1 })
			tk := st.takeoverList()[0]
			if d := tk.at.Sub(tk.prevAt); d < testLease.Duration+testLease.Skew || d > testLease.Duration+testLease.Skew+2*testLease.Renew+time.Second {
				t.Fatalf("B took over %s after A's last write, want the lease and the margin", d)
			}
		})
	}
}
