package writerd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"connectrpc.com/connect"

	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
)

// The lease of audit's record 0020, "One active replica by lease". The writer of a project may run as several replicas of which
// one is active: the one that holds the lease, one item of atoom's store port. The holder renews it well before it expires and
// stops writing when no renewal has been confirmed for two thirds of it, counted on the clock that does not step. A standby holds
// nothing, opens no stream of the transport and writes nothing; it takes the lease over only when the item's version has not
// changed for the lease and a margin on its own clock that does not step, by a conditional write on that version. The version
// that write makes is the lease's epoch. The epoch is in the writer's state, in every checkpoint and in every seal entry, and a writer refuses to put a state,
// sign a checkpoint or move a pointer when the state names a higher epoch than its own (fence).
//
// The item is never deleted and has no expiry in the store: the store numbers the versions of an item that it keeps, and starts
// again at 1 for one that was removed, so an item that lives for ever is a version that only grows. The expiry in the item's
// bytes, on the holder's wall clock, is for people: no replica decides by another's clock.
//
// The holder's blob requests carry its stop point as their deadline (lease.stop), so nothing it sends reaches the blob after it:
// a standby takes over at least a third of the lease and the margin later. A write-once object that a stale holder still
// manages to create is handled where it is met: a partial bundle beyond the log that does not continue it is skipped (tree.go,
// groups), and a full one stops the log with ErrStaleBundle.

const (
	// DefaultLeaseDuration is how long a lease lasts after the write that made or renewed it.
	DefaultLeaseDuration = 30 * time.Second
	// DefaultLeaseRenew is how often the holder renews it. It must be at most a third of the lease.
	DefaultLeaseRenew = 10 * time.Second
	// DefaultLeaseSkew is the margin a standby waits past the lease, on its own clock, before it takes the lease over.
	DefaultLeaseSkew = 5 * time.Second
)

// ErrStaleEpoch is a write refused because the writer's state names a higher epoch than this writer's lease: another replica
// holds the lease, or held it after this one.
var ErrStaleEpoch = errors.New("writer: the writer's state names a higher epoch than this writer's lease")

// errLeaseLost is a write refused because this replica no longer holds the lease, or cannot tell that it does.
var errLeaseLost = errors.New("writer: this replica no longer holds the lease")

// Lease configures a writer that runs under a lease. The zero durations are the defaults.
type Lease struct {
	// Store is the store port that keeps the lease item. It must declare strict durability.
	Store Store
	// Duration is how long the lease lasts after a write; Renew how often the holder renews it; Skew the margin a standby waits
	// past the expiry.
	Duration, Renew, Skew time.Duration
}

// CheckLease refuses figures of a lease that cannot hold: a lease, a renewal period or a margin that is not positive, or a renewal
// period over a third of the lease (record 0020).
func CheckLease(duration, renew, skew time.Duration) error {
	switch {
	case duration <= 0:
		return errors.New("the lease must be longer than zero")
	case renew <= 0:
		return errors.New("the renewal period must be longer than zero")
	case skew <= 0:
		return errors.New("the clock margin must be longer than zero")
	case 3*renew > duration:
		return fmt.Errorf("the renewal period %s is more than a third of the lease %s", renew, duration)
	}
	return nil
}

// LeaseKey is the key of the lease item of a project: one item per project and scope.
func LeaseKey(scope, project string) string {
	return "audit-writer/" + scope + "/" + project + "/lease"
}

// leaseValue is the bytes of the lease item: who holds it and until when, in milliseconds of the holder's wall clock, and the
// number of the write among the writes of its owner, so that no two writes of one owner have the same bytes: a replica that finds
// its own bytes in the item knows which of its writes landed.
type leaseValue struct {
	Owner   string `json:"owner"`
	Expires int64  `json:"expires_ms"`
	Seq     uint64 `json:"seq"`
}

// lease is one replica's view of the lease.
type lease struct {
	store            Store
	key, owner       string
	dur, renew, skew time.Duration
	now              func() time.Time
	mono             func() time.Duration
	sleep            func(ctx context.Context, d time.Duration)
	mu               sync.Mutex
	epoch            uint64        // the version the takeover wrote; 0 while a standby
	version          uint64        // the item's version as this replica last wrote it
	confirmed        time.Duration // when the last confirmed write was sent, on mono
	lost             bool
	standbyLogged    bool
	seq              uint64 // the number of this replica's last write
}

// newLease makes the lease of a writer. The owner id is the replica's name and a random part drawn at start, so that a replica
// that starts again is a new owner and never takes a lease it held before for its own.
func newLease(cfg *Lease, scope, project, instance string, now func() time.Time, mono func() time.Duration,
	sleep func(context.Context, time.Duration),
) (*lease, error) {
	if cfg.Store == nil {
		return nil, errors.New("writerd: the lease needs a store")
	}
	l := &lease{store: cfg.Store, key: LeaseKey(scope, project), dur: cfg.Duration, renew: cfg.Renew, skew: cfg.Skew,
		now: now, mono: mono, sleep: sleep}
	if l.dur == 0 {
		l.dur = DefaultLeaseDuration
	}
	if l.renew == 0 {
		l.renew = DefaultLeaseRenew
	}
	if l.skew == 0 {
		l.skew = DefaultLeaseSkew
	}
	if err := CheckLease(l.dur, l.renew, l.skew); err != nil {
		return nil, fmt.Errorf("writerd: %w", err)
	}
	var r [8]byte
	if _, err := rand.Read(r[:]); err != nil {
		return nil, err
	}
	l.owner = instance + "-" + hex.EncodeToString(r[:])
	return l, nil
}

// strict refuses a store that does not declare strict durability: a lossy store could forget the lease, and two replicas would
// both write (record 0020). One that declares nothing, or does not answer Capabilities, is refused too.
func (l *lease) strict(ctx context.Context) error {
	res, err := l.store.Capabilities(ctx, connect.NewRequest(&storev1alpha1.CapabilitiesRequest{}))
	if err != nil {
		return fmt.Errorf("the lease store's capabilities: %w", err)
	}
	switch res.Msg.GetDurability() {
	case storev1alpha1.Durability_DURABILITY_STRICT:
		return nil
	case storev1alpha1.Durability_DURABILITY_LOSSY:
		return fmt.Errorf("the lease store %q is lossy: it could forget the lease and let two replicas write; give a strict store", res.Msg.GetStore())
	default:
		return fmt.Errorf("the lease store %q declares no durability: the lease needs a strict store", res.Msg.GetStore())
	}
}

// acquire waits as a standby until this replica holds the lease, and returns its epoch. It reads the item; when it is absent it
// creates it. Otherwise it takes it over only when the item's version has not changed for the lease and the margin, counted on
// this replica's own clock that does not step from when it first saw that version, by a conditional write on that version: no
// clock of another replica is read, and the expiry in the item is for people. Any write in between, a renewal included, makes
// the conditional write fail, and it reads again. An item that names this replica's own owner id (a write whose reply was lost,
// or a hold this replica stopped while nobody took it) is taken back at once by a conditional write on its version, with a new
// epoch.
func (l *lease) acquire(ctx context.Context) (uint64, error) {
	l.mu.Lock()
	l.epoch, l.lost = 0, false
	l.mu.Unlock()
	var (
		seen   uint64        // the version this replica watches
		seenAt time.Duration // when it first saw it, on mono
	)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		cond := &storev1alpha1.Condition{Key: []byte(l.key)}
		res, err := l.store.Get(ctx, connect.NewRequest(&storev1alpha1.ItemGetRequest{Key: []byte(l.key), Linearizable: true}))
		switch {
		case connect.CodeOf(err) == connect.CodeNotFound:
			cond.Expect = &storev1alpha1.Condition_Absent{Absent: true}
		case err != nil:
			slog.Warn("the lease cannot be read; trying again", "err", err)
			l.sleep(ctx, l.renew)
			continue
		default:
			var v leaseValue
			if err := json.Unmarshal(res.Msg.GetItem().GetValue(), &v); err != nil || v.Owner == "" {
				return 0, errors.New("the lease item is not a lease of this writer")
			}
			ver := res.Msg.GetItem().GetVersion()
			if v.Owner != l.owner {
				if ver != seen {
					seen, seenAt = ver, l.mono()
				}
				if wait := seenAt + l.dur + l.skew - l.mono(); wait > 0 {
					if !l.standbyLogged {
						l.standbyLogged = true
						slog.Info("another replica holds the lease; this replica waits as a standby", "holder", bounded(v.Owner))
					}
					l.sleep(ctx, min(wait, l.renew))
					continue
				}
			}
			cond.Expect = &storev1alpha1.Condition_Version{Version: ver}
		}
		sent := l.mono()
		ver, _, err := l.write(ctx, cond)
		if connect.CodeOf(err) == connect.CodeAborted {
			continue // another replica wrote first
		}
		if err != nil {
			slog.Warn("the lease cannot be taken; trying again", "err", err)
			l.sleep(ctx, l.renew)
			continue
		}
		// The epoch is the version of the write that took the lease: every hold has its own, one that taking back an item that
		// already named this replica included.
		l.mu.Lock()
		l.epoch, l.version, l.confirmed, l.lost, l.standbyLogged = ver, ver, sent, false, false
		l.mu.Unlock()
		return ver, nil
	}
}

// ownedBy says that the item names this replica's owner id.
func (l *lease) ownedBy(it *storev1alpha1.DriverItem) bool {
	var v leaseValue
	return it != nil && json.Unmarshal(it.GetValue(), &v) == nil && v.Owner == l.owner
}

// write makes or renews the lease under the condition, with an expiry one lease from now, and returns the version it made and
// the bytes it sent.
func (l *lease) write(ctx context.Context, cond *storev1alpha1.Condition) (uint64, []byte, error) {
	l.mu.Lock()
	l.seq++
	seq := l.seq
	l.mu.Unlock()
	value, err := json.Marshal(leaseValue{Owner: l.owner, Expires: l.now().Add(l.dur).UnixMilli(), Seq: seq})
	if err != nil {
		return 0, nil, err
	}
	res, err := l.store.Transact(ctx, connect.NewRequest(&storev1alpha1.TransactRequest{
		Conditions: []*storev1alpha1.Condition{cond},
		Puts:       []*storev1alpha1.Put{{Key: []byte(l.key), Value: value}},
	}))
	if err != nil {
		return 0, value, err
	}
	if items := res.Msg.GetItems(); len(items) == 1 && items[0].GetVersion() > 0 {
		return items[0].GetVersion(), value, nil
	}
	return 0, value, errors.New("the lease store did not say the version it wrote")
}

// left is how long this replica may still write: two thirds of the lease after the last confirmed write was sent.
func (l *lease) left() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lost || l.epoch == 0 {
		return 0
	}
	return l.confirmed + 2*l.dur/3 - l.mono()
}

// valid says that this replica holds the lease and may write.
func (l *lease) valid() bool { return l.left() > 0 }

// keep renews the lease every renewal period until ctx ends. When a renewal finds that another replica wrote the item, or no
// renewal has been confirmed for two thirds of the lease, it marks the lease lost and ends hold with errLeaseLost: the writer
// stops taking deliveries, abandons its batch, writes nothing more and closes its stream.
func (l *lease) keep(ctx context.Context, hold context.CancelCauseFunc) {
	tick := time.NewTicker(l.renew)
	defer tick.Stop()
	lose := func(why string, attrs ...any) {
		l.mu.Lock()
		l.lost = true
		l.mu.Unlock()
		slog.Error("this replica lost the lease: it stops writing", append([]any{"why", why}, attrs...)...)
		hold(errLeaseLost)
	}
	now := false // renew at once, without waiting for the tick
	for {
		left := l.left()
		if left <= 0 {
			lose("no renewal was confirmed for two thirds of the lease")
			return
		}
		if !now {
			deadline := time.NewTimer(left)
			select {
			case <-ctx.Done():
				deadline.Stop()
				return
			case <-deadline.C:
				continue
			case <-tick.C:
				deadline.Stop()
			}
		}
		now = false
		// A renewal waits no longer than the time this replica may still write.
		left = l.left()
		if left <= 0 {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, left)
		l.mu.Lock()
		ver := l.version
		l.mu.Unlock()
		sent := l.mono()
		nv, sentValue, err := l.write(rctx, &storev1alpha1.Condition{Key: []byte(l.key), Expect: &storev1alpha1.Condition_Version{Version: ver}})
		cancel()
		switch {
		case err == nil:
			l.mu.Lock()
			l.version, l.confirmed = nv, sent
			l.mu.Unlock()
		case ctx.Err() != nil:
			return
		case connect.CodeOf(err) == connect.CodeAborted:
			// The version moved. When the item still names this replica, a renewal of its own landed earlier and its reply was
			// lost: its version is taken, and a renewal follows at once, since that write's time is not known. When the item
			// names another owner, another replica wrote it. When it cannot be read, nobody knows whose write moved it: the
			// lease is not taken for lost on a guess, the next renewal asks again, and no confirmation for two thirds of the
			// lease ends the hold as it does for any failed renewal.
			v, _, ok, rerr := l.own(ctx)
			switch {
			case ok:
				l.mu.Lock()
				l.version = v
				l.mu.Unlock()
				slog.Warn("a renewal of the lease landed but its reply was lost; its version is taken")
				now = true
			case rerr != nil:
				slog.Warn("a renewal of the lease was refused and the item cannot be read to say whose write moved it", "err", rerr)
			default:
				lose("another replica wrote the lease")
				return
			}
		default:
			// The reply did not come. When the item holds the very bytes this write sent, at the next version, this write landed:
			// it was sent at sent, so it confirms the lease from then. When it holds other bytes of this replica's, an earlier
			// write landed late: its version is taken, nothing is confirmed, and a renewal follows at once.
			if v, have, ok, _ := l.own(ctx); ok && v > ver {
				mine := v == ver+1 && bytes.Equal(have, sentValue)
				l.mu.Lock()
				l.version = v
				if mine {
					l.confirmed = sent
				}
				l.mu.Unlock()
				slog.Warn("a renewal of the lease landed but its reply was lost; its version is taken", "this_write", mine)
				now = !mine
				continue
			}
			slog.Warn("the lease was not renewed", "err", err)
		}
	}
}

// own reads the item and returns its version and its bytes when it names this replica's owner id. A failed read is the error, and
// says nothing of whose the item is: ok is false for it, as it is for an item of another owner (nil error).
func (l *lease) own(ctx context.Context) (uint64, []byte, bool, error) {
	left := l.left()
	if left <= 0 {
		return 0, nil, false, errLeaseLost
	}
	rctx, cancel := context.WithTimeout(ctx, left)
	defer cancel()
	res, err := l.store.Get(rctx, connect.NewRequest(&storev1alpha1.ItemGetRequest{Key: []byte(l.key), Linearizable: true}))
	if err != nil {
		return 0, nil, false, err
	}
	if !l.ownedBy(res.Msg.GetItem()) {
		return 0, nil, false, nil
	}
	return res.Msg.GetItem().GetVersion(), res.Msg.GetItem().GetValue(), true, nil
}

// stop is the time after which this replica sends nothing to the blob: its stop point, two thirds of the lease after the last
// confirmed write was sent. Every blob request of the holder carries it as its deadline, so a request that waited past it is
// never sent, and a standby takes over at least a third of the lease and the margin after it. false while it holds no lease.
func (l *lease) stop() (time.Time, bool) {
	l.mu.Lock()
	held := l.epoch > 0
	l.mu.Unlock()
	if !held {
		return time.Time{}, false
	}
	return time.Now().Add(l.left()), true
}

// fence refuses a write of this writer when the state names a higher epoch than its own lease, or when, under a lease, it no
// longer holds it (record 0020: "a writer refuses to put a state, sign a checkpoint or move a pointer when the state names a
// higher epoch than its own lease"). A writer without a lease is of epoch 0, so it refuses a state that a holder wrote.
func (s *Server) fence(st stateDoc) error {
	if st.Epoch > s.epoch {
		return fmt.Errorf("%w: the state names epoch %d and this writer's lease is epoch %d", ErrStaleEpoch, st.Epoch, s.epoch)
	}
	if s.lease != nil && !s.lease.valid() {
		return errLeaseLost
	}
	return nil
}

// stateUnmoved, under a lease, reads the writer's state and refuses to go on when another writer has put it since this one read
// or wrote it: with ErrStaleEpoch when it names a higher epoch than this writer's lease, and with the fence otherwise. A writer
// without a lease does not read it: the conditional put of the state is its fence, as before the lease.
func (s *Server) stateUnmoved(ctx context.Context) error {
	if s.lease == nil {
		return nil
	}
	if err := s.fence(s.state.doc); err != nil {
		return err
	}
	data, etag, err := s.blob.get(ctx, statePath)
	if err != nil && !errors.Is(err, errAbsent) {
		return err
	}
	if etag == s.state.etag {
		return nil
	}
	var doc struct {
		Epoch uint64 `json:"epoch"`
	}
	_ = json.Unmarshal(data, &doc)
	if err := s.fence(stateDoc{Epoch: doc.Epoch}); err != nil {
		return err
	}
	return fmt.Errorf("%w: the writer's state has moved", ErrFence)
}

// explain says why a write that the fence refused was refused, when the reason is a newer epoch: it reads the state again, and a
// state that names a higher epoch than this writer's lease turns the refusal into ErrStaleEpoch.
func (s *Server) explain(ctx context.Context, err error) error {
	if !errors.Is(err, ErrFence) || errors.Is(err, ErrStaleEpoch) {
		return err
	}
	st, lerr := loadState(ctx, s.blob)
	if lerr != nil || st.doc.Epoch <= s.epoch {
		return err
	}
	return fmt.Errorf("%w: the state names epoch %d and this writer's lease is epoch %d: %w", ErrStaleEpoch, st.doc.Epoch, s.epoch, err)
}

// runLeased runs a writer under its lease: a standby until it holds the lease, then the holder until it loses it, then a standby
// again. A failure while it holds the lease stops it, as it stops a writer without a lease.
func (s *Server) runLeased(ctx context.Context) error {
	if err := s.lease.strict(ctx); err != nil {
		return err
	}
	for {
		epoch, err := s.lease.acquire(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		slog.Info("this replica holds the lease", "epoch", epoch)
		hold, release := context.WithCancelCause(ctx)
		kept := make(chan struct{})
		go func() {
			defer close(kept)
			s.lease.keep(hold, release)
		}()
		s.epoch = epoch
		err = s.serve(hold)
		lost := errors.Is(context.Cause(hold), errLeaseLost) || errors.Is(err, ErrStaleEpoch) || errors.Is(err, errLeaseLost)
		release(errLeaseLost)
		<-kept
		s.epoch = 0
		if ctx.Err() != nil {
			return nil
		}
		if !lost {
			return err
		}
		slog.Warn("this replica waits as a standby", "epoch", epoch, "err", err)
	}
}
