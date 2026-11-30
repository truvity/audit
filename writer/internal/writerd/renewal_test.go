package writerd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
)

// The renewals of a holder, driven through keep against a store that answers by a script: replies that are lost, writes that land
// late, a version that moves. The holder's clock moves only with the store's writes, so what each renewal sent is known.

// step is what the scripted store does with one write of the lease.
type step int

const (
	pass         step = iota // apply it and answer
	applyAndLose             // apply it and lose the reply
	holdBack                 // keep it unapplied and lose the reply
	releaseHeld              // apply the write held before, then lose the reply of this one without applying it
	down                     // apply nothing and answer unavailable
	takenAway                // another replica writes the item first, then this write is tried
)

// scriptStore is the store of the lease as one replica reaches it, answering its writes by a script. Each write moves the
// replica's clock by 10 ms, so every write is sent at its own time, and sentAt records the time of each.
type scriptStore struct {
	inner *leaseStore
	clk   *manualClock

	mu       sync.Mutex
	script   []step
	getFails int // the next Gets that fail
	held     *connect.Request[storev1alpha1.TransactRequest]
	sentAt   []time.Duration
}

func (s *scriptStore) Capabilities(ctx context.Context, r *connect.Request[storev1alpha1.CapabilitiesRequest]) (*connect.Response[storev1alpha1.CapabilitiesResponse], error) {
	return s.inner.Capabilities(ctx, r)
}

func (s *scriptStore) Get(ctx context.Context, r *connect.Request[storev1alpha1.ItemGetRequest]) (*connect.Response[storev1alpha1.ItemGetResponse], error) {
	s.mu.Lock()
	fail := s.getFails > 0
	if fail {
		s.getFails--
	}
	s.mu.Unlock()
	if fail {
		return nil, storeDown()
	}
	return s.inner.Get(ctx, r)
}

func (s *scriptStore) Transact(ctx context.Context, r *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	s.mu.Lock()
	s.sentAt = append(s.sentAt, s.clk.mono())
	next := pass
	if len(s.script) > 0 {
		next, s.script = s.script[0], s.script[1:]
	}
	s.mu.Unlock()
	defer s.clk.advance(10 * time.Millisecond)
	lost := connect.NewError(connect.CodeUnavailable, errors.New("the reply was lost"))
	switch next {
	case applyAndLose:
		_, _ = s.inner.Transact(ctx, r)
		return nil, lost
	case holdBack:
		s.mu.Lock()
		s.held = r
		s.mu.Unlock()
		return nil, lost
	case releaseHeld:
		s.mu.Lock()
		held := s.held
		s.mu.Unlock()
		if _, err := s.inner.Transact(ctx, held); err != nil {
			return nil, err
		}
		return nil, lost
	case down:
		return nil, storeDown()
	case takenAway:
		other := &leaseValue{Owner: "replica-b-0000000000000000", Expires: time.Now().Add(time.Minute).UnixMilli(), Seq: 1}
		writeOther(ctx, s.inner, other)
	}
	return s.inner.Transact(ctx, r)
}

// writeOther writes the lease as another replica, unconditionally.
func writeOther(ctx context.Context, st *leaseStore, v *leaseValue) {
	b, _ := json.Marshal(v)
	_, _ = st.Transact(ctx, connect.NewRequest(&storev1alpha1.TransactRequest{
		Puts: []*storev1alpha1.Put{{Key: []byte(LeaseKey(testScope, testProject)), Value: b}},
	}))
}

func (s *scriptStore) writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sentAt)
}

func (s *scriptStore) sent(i int) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sentAt[i]
}

// keeper is a lease that took the lease and renews it every 50 ms on the real clock, until the test ends.
type keeper struct {
	l     *lease
	store *scriptStore
	hold  context.Context
	done  chan struct{}
}

func newKeeper(t *testing.T, script []step, getFails int) *keeper {
	t.Helper()
	clk := newManualClock()
	ss := &scriptStore{inner: newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT), clk: clk}
	l, err := newLease(&Lease{Store: ss, Duration: 30 * time.Second, Renew: 50 * time.Millisecond, Skew: time.Second},
		testScope, testProject, "replica-a", time.Now, clk.mono, clk.sleep)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.acquire(context.Background()); err != nil { // the first write, by the script's first step: pass
		t.Fatal(err)
	}
	ss.mu.Lock()
	ss.script, ss.getFails = script, getFails
	ss.mu.Unlock()
	hold, release := context.WithCancelCause(context.Background())
	k := &keeper{l: l, store: ss, hold: hold, done: make(chan struct{})}
	go func() {
		defer close(k.done)
		l.keep(hold, release)
	}()
	t.Cleanup(func() {
		release(nil)
		<-k.done
	})
	return k
}

func (k *keeper) state() (version uint64, confirmed time.Duration, lost bool) {
	k.l.mu.Lock()
	defer k.l.mu.Unlock()
	return k.l.version, k.l.confirmed, k.l.lost
}

// A renewal whose reply was lost and that landed confirms the lease from when it was sent.
//
// verifies: REQ-AUDIT-253
func TestALostReplyOfARenewalThatLandedConfirmsItsOwnSendTime(t *testing.T) {
	k := newKeeper(t, []step{applyAndLose, down, down, down, down, down}, 0)
	wait(t, "the renewals", func() bool { return k.store.writes() >= 4 })
	v, confirmed, lost := k.state()
	if lost || v != 2 || confirmed != k.store.sent(1) {
		t.Fatalf("version %d, confirmed at %s (the lost renewal was sent at %s), lost %v", v, confirmed, k.store.sent(1), lost)
	}
}

// A renewal whose reply was lost and that did not land, while an earlier renewal of the same version lands late: the item names
// this replica at the next version, but with the earlier write's bytes. Its version is taken, and nothing is confirmed: the lease
// still counts from the last renewal that was confirmed.
//
// verifies: REQ-AUDIT-253
func TestALateEarlierRenewalIsNotCreditedToTheLaterOne(t *testing.T) {
	k := newKeeper(t, []step{holdBack, releaseHeld, down, down, down, down, down, down}, 0)
	wait(t, "the renewals", func() bool { return k.store.writes() >= 5 })
	v, confirmed, lost := k.state()
	if lost || v != 2 || confirmed != k.store.sent(0) {
		t.Fatalf("version %d, confirmed at %s, want the take's %s: the later write was credited (%s), lost %v",
			v, confirmed, k.store.sent(0), k.store.sent(2), lost)
	}
}

// A renewal that landed with its reply lost, and whose item could not be read then: the next renewal finds the version moved,
// reads the item, finds this replica's owner id, takes the version and renews at once, and the hold goes on.
//
// verifies: REQ-AUDIT-253
func TestAMovedVersionThatIsTheHoldersOwnIsTakenAndRenewedAtOnce(t *testing.T) {
	k := newKeeper(t, []step{applyAndLose, pass, pass}, 1)
	wait(t, "the renewals", func() bool { return k.store.writes() >= 4 })
	v, confirmed, lost := k.state()
	if lost || k.hold.Err() != nil {
		t.Fatal("the holder lost its lease to its own write")
	}
	if v < 3 || confirmed < k.store.sent(3) {
		t.Fatalf("version %d, confirmed at %s; want the renewal after the moved version, sent at %s", v, confirmed, k.store.sent(3))
	}
}

// A renewal that finds the item written by another replica loses the lease at once.
//
// verifies: REQ-AUDIT-233
func TestAMovedVersionOfAnotherReplicaLosesTheLease(t *testing.T) {
	k := newKeeper(t, []step{takenAway}, 0)
	wait(t, "the hold to end", func() bool { return k.hold.Err() != nil })
	if !errors.Is(context.Cause(k.hold), errLeaseLost) {
		t.Fatalf("the hold ended with %v, want the lost lease", context.Cause(k.hold))
	}
}

// The state and the pointer are put with the holder's stop point as their deadline: a put held past it is not sent, and the
// failure is the lost lease, not a failure the writer stops for. A new holder finishes what was left.
//
// verifies: REQ-AUDIT-251
func TestAPutDelayedPastTheStopPointIsNeverSent(t *testing.T) {
	for _, on := range []string{"writer-state", "/checkpoint"} {
		t.Run(on, func(t *testing.T) {
			e := newEnv(t)
			em := emitterOf(t, e)
			st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
			r := e.replica("replica-a", st, testLease)
			a := r.holder(t)
			process(t, a, newMessage(t, em, "key.sign", "acme"))
			state, err := os.ReadFile(filepath.Join(e.root, "state", "writer-state"))
			if err != nil {
				t.Fatal(err)
			}
			pointer, err := os.ReadFile(filepath.Join(e.logDir(), "checkpoint"))
			if err != nil {
				t.Fatal(err)
			}
			r.blob.mu.Lock()
			for _, dl := range r.blob.putDeadlines {
				if dl.IsZero() {
					r.blob.mu.Unlock()
					t.Fatal("a put of the holder has no deadline")
				}
			}
			r.blob.mu.Unlock()

			r.blob.putDelayOn.Store(&on)
			r.blob.putDelay.Store(int64(testLease.Duration))
			err = a.processBatch(context.Background(), deliveries(newMessage(t, em, "key.sign", "acme")))
			if !errors.Is(err, errLeaseLost) || connect.CodeOf(err) != connect.CodeDeadlineExceeded {
				t.Fatalf("a put held past the stop point = %v, want the lost lease", err)
			}
			if on == "writer-state" {
				if have, _ := os.ReadFile(filepath.Join(e.root, "state", "writer-state")); string(have) != string(state) {
					t.Fatal("the state was put past the stop point")
				}
			}
			if have, _ := os.ReadFile(filepath.Join(e.logDir(), "checkpoint")); string(have) != string(pointer) {
				t.Fatal("the pointer was put past the stop point")
			}
			b := e.replica("replica-b", st, longLease).holder(t)
			process(t, b, newMessage(t, em, "key.sign", "acme"))
			e.mustVerify(t)
		})
	}
}

// A holder whose write reaches its stop point before keep has noticed that the lease ran out does not exit: it becomes a standby,
// takes its own lease back, and goes on.
//
// verifies: REQ-AUDIT-251
func TestAWriteAtTheStopPointMakesTheHolderAStandbyAndNotAnExit(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, testLease)
	ra := a.start(t)
	wait(t, "A to hold the lease", func() bool { o, _ := a.tr.times(); return len(o) == 1 })
	a.blob.delayOnce.Store(int64(2 * testLease.Duration))
	m := newMessage(t, em, "key.sign", "acme")
	e.push(m)
	wait(t, "the message after A took its lease back", func() bool { return e.tr.ackedCount() == 1 })
	select {
	case <-ra.finished:
		t.Fatalf("A exited: %v", ra.err)
	default:
	}
	if o, _ := a.tr.times(); len(o) < 2 {
		t.Fatalf("A opened %d streams, want a second after it took its lease back", len(o))
	}
	e.mustVerify(t)
	if recs := recordEntries(logEntries(t, e.logDir())); len(recs) != 1 || recs[0]["metadata"].(map[string]any)["uid"] != m.uid {
		t.Fatalf("%d record entries, want the message once", len(recs))
	}
}
