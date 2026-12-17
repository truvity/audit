package writerd

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	tdlog "github.com/transparency-dev/formats/log"
	tdnote "github.com/transparency-dev/formats/note"
	"golang.org/x/mod/sumdb/note"

	blobv1alpha1 "github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1"
	"github.com/truvity/atoom/common/refusal"
	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
)

// The tests of the lease (audit's record 0020, "One active replica by lease"): two replicas of one project over one store, one
// blob, one seal key and one transport, as two pods of a Deployment are.

// ---- the store of the lease

// leaseStore stands in for atoom's store port as the lease calls it: items in a map, with the conditions (absent, version) and
// the versions of the contract (1 at creation, one more at each change), the durability the test gives it, and a record of every
// write that gave the lease to another owner. atoom ships no Go store that keeps items in memory (store/memory is Rust).
type leaseStore struct {
	durability   storev1alpha1.Durability
	capabilities bool

	mu        sync.Mutex
	items     map[string]*storev1alpha1.DriverItem
	written   map[string]time.Time // when each item was last written
	takeovers []takeover
}

// takeover is a write that gave the lease to another owner.
type takeover struct {
	from, to    string
	prevExpires int64     // the expiry the previous holder wrote, in milliseconds
	prevAt      time.Time // when the previous holder's last write was applied
	at          time.Time // when the write was applied
	version     uint64    // the version it made: the new holder's epoch
}

var _ Store = (*leaseStore)(nil)

func newLeaseStore(d storev1alpha1.Durability) *leaseStore {
	return &leaseStore{durability: d, capabilities: true, items: map[string]*storev1alpha1.DriverItem{}, written: map[string]time.Time{}}
}

func (s *leaseStore) Capabilities(context.Context, *connect.Request[storev1alpha1.CapabilitiesRequest]) (*connect.Response[storev1alpha1.CapabilitiesResponse], error) {
	if !s.capabilities {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("no capabilities"))
	}
	return connect.NewResponse(&storev1alpha1.CapabilitiesResponse{Store: "test", Durability: s.durability}), nil
}

func (s *leaseStore) Get(_ context.Context, req *connect.Request[storev1alpha1.ItemGetRequest]) (*connect.Response[storev1alpha1.ItemGetResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[string(req.Msg.GetKey())]
	if !ok {
		return nil, refusal.New(connect.CodeNotFound, "absent", "key")
	}
	return connect.NewResponse(&storev1alpha1.ItemGetResponse{Item: &storev1alpha1.DriverItem{Key: it.Key, Version: it.Version, Value: slices.Clone(it.Value)}}), nil
}

func (s *leaseStore) Transact(_ context.Context, req *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range req.Msg.GetConditions() {
		it, exists := s.items[string(c.GetKey())]
		switch e := c.GetExpect().(type) {
		case *storev1alpha1.Condition_Absent:
			if exists {
				return nil, refusal.New(connect.CodeAborted, "version", "conditions[0]")
			}
		case *storev1alpha1.Condition_Version:
			if !exists || it.GetVersion() != e.Version {
				return nil, refusal.New(connect.CodeAborted, "version", "conditions[0]")
			}
		default:
			return nil, refusal.New(connect.CodeInvalidArgument, "batch", "conditions[0]")
		}
	}
	out := &storev1alpha1.TransactResponse{}
	for _, p := range req.Msg.GetPuts() {
		v := uint64(1)
		old, had := s.items[string(p.GetKey())]
		prevAt := s.written[string(p.GetKey())]
		s.written[string(p.GetKey())] = time.Now()
		if had {
			v = old.GetVersion() + 1
			var was, now leaseValue
			_ = json.Unmarshal(old.GetValue(), &was)
			_ = json.Unmarshal(p.GetValue(), &now)
			if was.Owner != now.Owner {
				s.takeovers = append(s.takeovers, takeover{from: was.Owner, to: now.Owner, prevExpires: was.Expires, prevAt: prevAt, at: time.Now(), version: v})
			}
		}
		it := &storev1alpha1.DriverItem{Key: slices.Clone(p.GetKey()), Version: v, Value: slices.Clone(p.GetValue())}
		s.items[string(p.GetKey())] = it
		out.Items = append(out.Items, it)
	}
	return connect.NewResponse(out), nil
}

// lease is the value of the lease item and its version.
func (s *leaseStore) lease(t *testing.T) (leaseValue, uint64) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[LeaseKey(testScope, testProject)]
	if !ok {
		t.Fatal("no lease item")
	}
	var v leaseValue
	if err := json.Unmarshal(it.GetValue(), &v); err != nil {
		t.Fatal(err)
	}
	return v, it.GetVersion()
}

func (s *leaseStore) takeoverList() []takeover {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.takeovers)
}

// ---- one replica's view of the shared fakes

// cutStore is the store as one replica reaches it; cut makes every call fail, as a store the replica cannot reach, and loseReply
// applies that many writes and loses their replies.
type cutStore struct {
	Store
	cut       atomic.Bool
	cutGet    atomic.Bool // only the reads fail
	loseReply atomic.Int32
}

func storeDown() error {
	return connect.NewError(connect.CodeUnavailable, errors.New("the store went away"))
}

func (c *cutStore) Capabilities(ctx context.Context, r *connect.Request[storev1alpha1.CapabilitiesRequest]) (*connect.Response[storev1alpha1.CapabilitiesResponse], error) {
	if c.cut.Load() {
		return nil, storeDown()
	}
	return c.Store.Capabilities(ctx, r)
}

func (c *cutStore) Get(ctx context.Context, r *connect.Request[storev1alpha1.ItemGetRequest]) (*connect.Response[storev1alpha1.ItemGetResponse], error) {
	if c.cut.Load() || c.cutGet.Load() {
		return nil, storeDown()
	}
	return c.Store.Get(ctx, r)
}

func (c *cutStore) Transact(ctx context.Context, r *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	if c.cut.Load() {
		return nil, storeDown()
	}
	if c.loseReply.Add(-1) >= 0 {
		_, _ = c.Store.Transact(ctx, r)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the reply was lost"))
	}
	c.loseReply.Store(0)
	return c.Store.Transact(ctx, r)
}

// replicaBlob is the blob as one replica reaches it: it counts the replica's writes, and crashPointer makes its next put of a
// checkpoint pointer fail, as a process that dies there. delay holds each create that long before it is sent, and a create
// whose deadline passed meanwhile is not sent, as a client does not send a request past its deadline; deadlines keeps the
// deadline of each create.
type replicaBlob struct {
	Blob
	writes       atomic.Int64
	crashPointer atomic.Bool
	delay        atomic.Int64 // nanoseconds, before each create
	delayOnce    atomic.Int64 // nanoseconds, before the next create only
	putDelay     atomic.Int64 // nanoseconds, before each put whose path ends with putDelayOn
	putDelayOn   atomic.Pointer[string]

	mu           sync.Mutex
	deadlines    []time.Time // of each create
	putDeadlines []time.Time // of each put
}

// holdRequest waits d before a request is sent, and refuses to send it when its deadline passed meanwhile, as a client does.
func holdRequest(ctx context.Context, d time.Duration) error {
	if d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
		}
	}
	if err := ctx.Err(); err != nil {
		return connect.NewError(connect.CodeDeadlineExceeded, err)
	}
	return nil
}

func (b *replicaBlob) Create(ctx context.Context, r *connect.Request[blobv1alpha1.CreateRequest]) (*connect.Response[blobv1alpha1.CreateResponse], error) {
	dl, _ := ctx.Deadline()
	b.mu.Lock()
	b.deadlines = append(b.deadlines, dl)
	b.mu.Unlock()
	if err := holdRequest(ctx, time.Duration(b.delay.Load()+b.delayOnce.Swap(0))); err != nil {
		return nil, err
	}
	b.writes.Add(1)
	return b.Blob.Create(ctx, r)
}

func (b *replicaBlob) Put(ctx context.Context, r *connect.Request[blobv1alpha1.PutRequest]) (*connect.Response[blobv1alpha1.PutResponse], error) {
	if b.crashPointer.Load() && strings.HasSuffix(r.Msg.GetPath(), "/checkpoint") {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the replica died"))
	}
	dl, _ := ctx.Deadline()
	b.mu.Lock()
	b.putDeadlines = append(b.putDeadlines, dl)
	b.mu.Unlock()
	if on := b.putDelayOn.Load(); on != nil && strings.HasSuffix(r.Msg.GetPath(), *on) {
		if err := holdRequest(ctx, time.Duration(b.putDelay.Load())); err != nil {
			return nil, err
		}
	}
	b.writes.Add(1)
	return b.Blob.Put(ctx, r)
}

// replicaTransport is the transport as one replica reaches it: it records when the replica opened and closed a stream.
type replicaTransport struct {
	Transport
	mu             sync.Mutex
	opened, closed []time.Time
}

func (r *replicaTransport) Receive(ctx context.Context, maxBatch int) (Deliveries, error) {
	r.mu.Lock()
	r.opened = append(r.opened, time.Now())
	r.mu.Unlock()
	d, err := r.Transport.Receive(ctx, maxBatch)
	if err != nil {
		return nil, err
	}
	return &replicaDeliveries{Deliveries: d, r: r}, nil
}

func (r *replicaTransport) times() (opened, closed []time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.opened), slices.Clone(r.closed)
}

type replicaDeliveries struct {
	Deliveries
	r    *replicaTransport
	once sync.Once
}

func (d *replicaDeliveries) Close() error {
	d.once.Do(func() {
		d.r.mu.Lock()
		d.r.closed = append(d.r.closed, time.Now())
		d.r.mu.Unlock()
	})
	return d.Deliveries.Close()
}

// replica is one replica of the test project, over the environment's blob, key, documents and transport.
type replica struct {
	store *cutStore
	blob  *replicaBlob
	tr    *replicaTransport
	cfg   Config
}

// testLease is a lease short enough for a test: 600 ms, renewed every 200, with a margin of 100.
var testLease = Lease{Duration: 600 * time.Millisecond, Renew: 200 * time.Millisecond, Skew: 100 * time.Millisecond}

func (e *env) replica(name string, st Store, l Lease) *replica {
	r := &replica{store: &cutStore{Store: st}, blob: &replicaBlob{Blob: e.blob}, tr: &replicaTransport{Transport: e.cfg.Transport}}
	r.cfg = e.cfg
	r.cfg.Instance = name
	r.cfg.Blob, r.cfg.Transport = r.blob, r.tr
	l.Store = r.store
	r.cfg.Lease = &l
	return r
}

// start runs the replica until the test ends.
func (r *replica) start(t *testing.T) *running {
	t.Helper()
	s, err := New(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &running{s: s, cancel: cancel, finished: make(chan struct{})}
	go func() {
		run.err = s.Run(ctx)
		close(run.finished)
	}()
	t.Cleanup(func() { _ = run.stop(t) })
	return run
}

// stepClock is a clock that does not step and moves only when the replica it is given to waits: a standby waits the lease out at
// once, and a holder that waits for nothing never sees its lease run out, as a paused process does not.
type stepClock struct {
	mu  sync.Mutex
	now time.Duration
}

func (c *stepClock) mono() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *stepClock) sleep(_ context.Context, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now += d
}

// manualClock is a clock that does not step and moves only when the test advances it: a replica that waits on it waits until the
// test moves the clock past the end of its wait. A standby on it cannot take over before the test says that the time has passed,
// however slow the machine.
type manualClock struct {
	mu    sync.Mutex
	now   time.Duration
	moved chan struct{} // closed and replaced at each advance
	ticks int           // one at each wait begun and at each move a waiter saw
}

// seen is the count of waits begun and of moves seen by a waiter: after an advance, it grows once the replica has seen the move or
// has begun a new wait from the new time.
func (c *manualClock) seen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ticks
}

func newManualClock() *manualClock { return &manualClock{moved: make(chan struct{})} }

func (c *manualClock) mono() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) sleep(ctx context.Context, d time.Duration) {
	c.mu.Lock()
	until, last := c.now+d, c.now
	c.ticks++
	c.mu.Unlock()
	for {
		c.mu.Lock()
		now, moved := c.now, c.moved
		if now != last { // a move seen here, whether the wait woke for it or found it already made
			c.ticks++
			last = now
		}
		c.mu.Unlock()
		if now >= until {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-moved:
		}
	}
}

func (c *manualClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now += d
	close(c.moved)
	c.moved = make(chan struct{})
}

// holder is a replica that the test drives with processBatch: it has read its documents, taken the lease and recovered. Its
// clock is a stepClock, so a holder already there keeps the lease by its own clock, and the new one takes it over without a wait.
func (r *replica) holder(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	c := &stepClock{}
	r.cfg.Mono, r.cfg.Sleep = c.mono, c.sleep
	s, err := New(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if s.epoch, err = s.lease.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.recover(ctx); err != nil {
		t.Fatal(err)
	}
	return s
}

// epochOf is the epoch a seal entry names, or 0.
func epochOf(seal map[string]any) uint64 {
	w, _ := seal["writer"].(map[string]any)
	n, _ := w["epoch"].(float64)
	return uint64(n)
}

// stateEpoch is the epoch the writer's state names.
func stateEpoch(t *testing.T, e *env) uint64 {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, "state", "writer-state"))
	if err != nil {
		t.Fatal(err)
	}
	var doc stateDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Epoch
}

// checkpointExt is the extension lines of a checkpoint file, as the test verifier reads them.
func checkpointExt(t *testing.T, e *env, rel string) []string {
	t.Helper()
	cp, err := openCheckpointFile(filepath.Join(e.logDir(), filepath.FromSlash(rel)), newC2SPVerifier(t, e.verifier()))
	if err != nil {
		t.Fatal(err)
	}
	return cp.ext
}

// ---- tests

// Two replicas: A holds the lease and writes, B waits and neither opens the stream nor writes. A dies after it put the state
// and signed the checkpoint of a batch, before the pointer and the acknowledgement. B takes the lease over only after A's expiry
// and the margin, finishes what A left, drops the messages the transport delivers again as repeats, and goes on. Every record is
// in the log once, and the epochs say which holder wrote what.
//
// verifies: REQ-AUDIT-231, REQ-AUDIT-256, REQ-AUDIT-236, REQ-AUDIT-014
func TestTheStandbyTakesOverAfterTheExpiryAndNothingIsLostOrStoredTwice(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	// A's lease is long, so a slow machine never makes it miss a renewal. B's clock moves only when the test moves it, after A
	// has died: B cannot take over before, and takes over once the lease and the margin have passed on its clock.
	a := e.replica("replica-a", st, longLease)
	b := e.replica("replica-b", st, longLease)
	bclk := newManualClock()
	b.cfg.Mono, b.cfg.Sleep = bclk.mono, bclk.sleep
	ra := a.start(t)
	wait(t, "A to hold the lease and open the stream", func() bool { o, _ := a.tr.times(); return len(o) == 1 })
	b.start(t)

	var sent []message
	batch := func(n int) {
		for range n {
			m := newMessage(t, em, "key.sign", "acme")
			sent = append(sent, m)
			e.push(m)
		}
	}
	batch(3)
	wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 3 })
	if o, _ := b.tr.times(); len(o) != 0 || b.blob.writes.Load() != 0 {
		t.Fatalf("the standby opened %d streams and wrote %d objects", len(o), b.blob.writes.Load())
	}

	a.blob.crashPointer.Store(true)
	batch(2)
	if err := ra.result(t); !errors.As(err, new(*fatalError)) {
		t.Fatalf("A returned %v, want the failure it died of", err)
	}
	if n := e.tr.ackedCount(); n != 3 {
		t.Fatalf("%d acknowledged; A died before it acknowledged its second batch", n)
	}
	// A's stream is closed before B opens one. Then B's clock moves a second at a time, and each step waits until B has seen it,
	// so B takes over at the first step that it may: when the lease and the margin have passed on its clock since it saw A's last
	// version. A takeover that ignored the margin would come at step 60, not 61.
	e.tr.waitIdle(context.Background())
	steps := 0
	for len(st.takeoverList()) == 0 {
		n := bclk.seen()
		bclk.advance(time.Second)
		steps++
		wait(t, "B to see the step", func() bool { return len(st.takeoverList()) > 0 || bclk.seen() > n })
	}
	if want := int((longLease.Duration + longLease.Skew) / time.Second); steps < want {
		t.Fatalf("B took over after %d s on its clock, want the lease and the margin, %d s", steps, want)
	}
	wait(t, "B to take over and acknowledge the batch A sealed", func() bool { return e.tr.ackedCount() == 5 })
	batch(2)
	wait(t, "B's own batch", func() bool { return e.tr.ackedCount() == 7 })

	// One takeover, from A to B, after A's expiry and the margin.
	tk := st.takeoverList()
	if len(tk) != 1 || !strings.HasPrefix(tk[0].from, "replica-a-") || !strings.HasPrefix(tk[0].to, "replica-b-") {
		t.Fatalf("takeovers = %+v, want one from A to B", tk)
	}
	epochB := tk[0].version
	if epochB <= 1 {
		t.Fatalf("B's epoch is %d, want more than A's 1", epochB)
	}
	if o, _ := b.tr.times(); len(o) == 0 || o[0].Before(tk[0].at) {
		t.Fatalf("B opened the stream at %v, before it held the lease at %v", o, tk[0].at)
	}

	// Every record once, in the order sent; the batch A sealed and B found again was not sealed twice.
	e.mustVerify(t)
	es := logEntries(t, e.logDir())
	recs := recordEntries(es)
	if len(recs) != len(sent) {
		t.Fatalf("%d record entries, want %d", len(recs), len(sent))
	}
	for i, m := range sent {
		if recs[i]["metadata"].(map[string]any)["uid"] != m.uid {
			t.Fatalf("entry %d is not message %d", i, i)
		}
	}
	var epochs []uint64
	for _, s := range sealEntries(es) {
		epochs = append(epochs, epochOf(s))
	}
	if !slices.Equal(epochs, []uint64{1, 1, epochB}) {
		t.Fatalf("the seal entries name the epochs %v, want [1 1 %d]", epochs, epochB)
	}
	if ext := checkpointExt(t, e, "checkpoints/7"); !slices.Equal(ext, []string{"epoch 1"}) {
		t.Fatalf("A's checkpoint of its second batch has the extension %q", ext)
	}
	if ext := checkpointExt(t, e, "checkpoint"); !slices.Equal(ext, []string{strings.TrimSuffix(epochLine(epochB), "\n")}) {
		t.Fatalf("the pointer has the extension %q, want B's epoch %d", ext, epochB)
	}
	if got := stateEpoch(t, e); got != epochB {
		t.Fatalf("the state names epoch %d, want B's %d", got, epochB)
	}
}

// A writes under epoch 1 and is paused. Its lease expires and B takes it over and writes. A wakes up, still within two thirds of
// its lease by its own clock, and tries a batch: it is refused before it writes anything, and the refusal names both epochs. A
// writer that starts on that state with an older lease, or none, is refused too.
//
// verifies: REQ-AUDIT-235
func TestAStaleWriterFailsAtItsFirstWriteAndSaysWhy(t *testing.T) {
	staleWriterFails(t, newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT))
}

// staleWriterFails is TestAStaleWriterFailsAtItsFirstWriteAndSaysWhy over the lease store st, which holds no lease yet.
func staleWriterFails(t *testing.T, st Store) {
	t.Helper()
	ctx := context.Background()
	e := newEnv(t)
	em := emitterOf(t, e)
	long := Lease{Duration: time.Minute, Renew: 10 * time.Second, Skew: time.Second}
	a := e.replica("replica-a", st, long).holder(t)
	process(t, a, newMessage(t, em, "key.sign", "acme"))

	b := e.replica("replica-b", st, long).holder(t)
	process(t, b, newMessage(t, em, "key.sign", "acme"))
	if a.epoch != 1 || b.epoch != 2 {
		t.Fatalf("the epochs are %d and %d, want 1 and 2", a.epoch, b.epoch)
	}

	before, acked := snapshot(t, e.root), e.tr.ackedCount()
	err := a.processBatch(ctx, deliveries(newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "globex")))
	if !errors.Is(err, ErrStaleEpoch) || !strings.Contains(err.Error(), "the state names epoch 2 and this writer's lease is epoch 1") {
		t.Fatalf("A's batch = %v, want a refusal that names both epochs", err)
	}
	if !maps.EqualFunc(before, snapshot(t, e.root), func(x, y []byte) bool { return string(x) == string(y) }) {
		t.Fatal("the stale writer wrote to the blob")
	}
	if e.tr.ackedCount() != acked {
		t.Fatal("the stale writer acknowledged")
	}

	if err := a.recover(ctx); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("A's start = %v, want the refusal of its epoch", err)
	}
	plain := e.writer()
	if err := plain.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := plain.recover(ctx); !errors.Is(err, ErrStaleEpoch) || !strings.Contains(err.Error(), "lease is epoch 0") {
		t.Fatalf("a writer without a lease on a leased log = %v, want the refusal of its epoch", err)
	}
	e.mustVerify(t)
}

// The fence also holds where the state is put: a writer that lost the put to a newer holder says why, and a new holder starts
// after it.
//
// verifies: REQ-AUDIT-235, REQ-AUDIT-254
func TestALostPutOfTheStateNamesTheNewerEpoch(t *testing.T) {
	lostPutNamesTheNewerEpoch(t, newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT))
}

// lostPutNamesTheNewerEpoch is TestALostPutOfTheStateNamesTheNewerEpoch over the lease store st, which holds no lease yet.
func lostPutNamesTheNewerEpoch(t *testing.T, st Store) {
	t.Helper()
	ctx := context.Background()
	e := newEnv(t)
	em := emitterOf(t, e)
	long := Lease{Duration: time.Minute, Renew: 10 * time.Second, Skew: time.Second}
	a := e.replica("replica-a", st, long).holder(t)
	process(t, a, newMessage(t, em, "key.sign", "acme"))
	b := e.replica("replica-b", st, long).holder(t)
	process(t, b, newMessage(t, em, "key.sign", "acme"))

	// A has passed the read of the state (a batch in flight when B took over) and writes another width than B did.
	entries, usage, err := a.sealEntries(ctx, nil, batchCounts{timeChecks: map[string]any{"run": true}}, nil, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	err = a.write(ctx, entries, usage, nil, nil, nil, time.Now().UnixMilli(), true)
	if err = a.explain(ctx, err); !errors.Is(err, ErrStaleEpoch) || !errors.Is(err, ErrFence) {
		t.Fatalf("A's write = %v, want the fence, explained by the newer epoch", err)
	}
	if got := stateEpoch(t, e); got != 2 {
		t.Fatalf("the state names epoch %d, want B's 2", got)
	}
	// A new holder starts on that log and goes on: what A created before its put lost is not the log's, and is skipped.
	c := e.replica("replica-c", st, long).holder(t)
	process(t, c, newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "acme"))
	e.mustVerify(t)
	if recs := recordEntries(logEntries(t, e.logDir())); len(recs) != 4 {
		t.Fatalf("%d record entries, want A's first, B's and C's two", len(recs))
	}
}

// The store goes away for the holder: no renewal is confirmed. It closes its stream and stops writing before its lease expires,
// writes and acknowledges nothing while it cannot renew, and takes the lease again, with a new epoch, when the store is back and
// the expiry and the margin have passed.
//
// verifies: REQ-AUDIT-233
func TestARenewalFailureStopsWritingBeforeTheExpiry(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	st := newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT)
	a := e.replica("replica-a", st, testLease)
	a.start(t)
	first := newMessage(t, em, "key.sign", "acme")
	e.push(first)
	wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 1 })

	cutAt := time.Now()
	a.store.cut.Store(true)
	wait(t, "A to close its stream", func() bool { _, c := a.tr.times(); return len(c) == 1 })
	_, closed := a.tr.times()
	held, epoch := st.lease(t)
	if closed[0].UnixMilli() >= held.Expires {
		t.Fatalf("A closed its stream at %d, not before its lease expired at %d", closed[0].UnixMilli(), held.Expires)
	}
	if d := closed[0].Sub(cutAt); d > testLease.Duration {
		t.Fatalf("A stopped %s after the store went away", d)
	}

	writes := a.blob.writes.Load()
	second := newMessage(t, em, "key.sign", "acme")
	e.push(second)
	time.Sleep(testLease.Duration + testLease.Skew)
	if o, _ := a.tr.times(); len(o) != 1 || a.blob.writes.Load() != writes || e.tr.ackedCount() != 1 {
		t.Fatalf("without its lease A opened %d streams, wrote %d objects and acknowledged %d", len(o), a.blob.writes.Load()-writes, e.tr.ackedCount()-1)
	}

	a.store.cut.Store(false)
	wait(t, "A to take the lease again and write", func() bool { return e.tr.ackedCount() == 2 })
	_, again := st.lease(t)
	if again <= epoch {
		t.Fatalf("A holds version %d again, want a new epoch above %d", again, epoch)
	}
	e.mustVerify(t)
	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != 2 || recs[1]["metadata"].(map[string]any)["uid"] != second.uid {
		t.Fatalf("%d record entries, want the two messages once each", len(recs))
	}
	seals := sealEntries(logEntries(t, e.logDir()))
	if got := epochOf(seals[len(seals)-1]); got <= 1 {
		t.Fatalf("the last seal entry names epoch %d, want the new one", got)
	}
}

// A store that may lose what it acknowledged could forget the lease and let two replicas write: the writer refuses it at the
// start, opens no stream and writes nothing. So does one that declares no durability, or does not say.
//
// verifies: REQ-AUDIT-231
func TestALossyLeaseStoreIsRefusedAtTheStart(t *testing.T) {
	for name, c := range map[string]struct {
		st   *leaseStore
		want string
	}{
		"lossy":           {newLeaseStore(storev1alpha1.Durability_DURABILITY_LOSSY), "is lossy"},
		"no durability":   {newLeaseStore(storev1alpha1.Durability_DURABILITY_UNSPECIFIED), "declares no durability"},
		"no capabilities": {&leaseStore{capabilities: false, items: map[string]*storev1alpha1.DriverItem{}, written: map[string]time.Time{}}, "capabilities"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			r := e.replica("replica-a", c.st, testLease)
			s, err := New(r.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Run(context.Background()); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Run = %v, want a refusal that says %q", err, c.want)
			}
			if err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Check = %v, want a refusal that says %q", err, c.want)
			}
			if o, _ := r.tr.times(); len(o) != 0 || r.blob.writes.Load() != 0 || len(c.st.items) != 0 {
				t.Fatal("the writer opened a stream, wrote or took a lease over a store it refuses")
			}
		})
	}
}

// The figures of a lease that cannot hold are refused: a renewal period over a third of the lease, a lease or a period that is
// not positive, a negative margin. The defaults are 30, 10 and 5 seconds.
//
// verifies: REQ-AUDIT-232
func TestLeaseSettingsThatCannotHoldAreRefused(t *testing.T) {
	if err := CheckLease(DefaultLeaseDuration, DefaultLeaseRenew, DefaultLeaseSkew); err != nil ||
		DefaultLeaseDuration != 30*time.Second || DefaultLeaseRenew != 10*time.Second || DefaultLeaseSkew != 5*time.Second {
		t.Fatalf("the defaults: %v", err)
	}
	if err := CheckLease(30*time.Second, 10*time.Second, time.Millisecond); err != nil {
		t.Fatalf("a third of the lease and a small margin: %v", err)
	}
	if err := CheckLease(30*time.Second, 10*time.Second, 0); err == nil {
		t.Fatal("a margin of zero was taken")
	}
	for name, l := range map[string]Lease{
		"renewal over a third":        {Duration: 30 * time.Second, Renew: 10*time.Second + time.Millisecond},
		"renewal of the lease":        {Duration: 30 * time.Second, Renew: 30 * time.Second},
		"negative lease":              {Duration: -time.Second},
		"negative renewal":            {Renew: -time.Second},
		"negative margin":             {Skew: -time.Second},
		"default lease, long renewal": {Renew: 11 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			r := e.replica("replica-a", newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT), l)
			if _, err := New(r.cfg); err == nil {
				t.Fatal("New took it")
			}
		})
	}
	e := newEnv(t)
	cfg := e.cfg
	cfg.Lease = &Lease{}
	if _, err := New(cfg); err == nil {
		t.Fatal("New took a lease without a store")
	}
}

// Every checkpoint of a writer under a lease carries its epoch as an extension line, which golang.org/x/mod/sumdb/note, the
// reference verifier of the signed-note standard and the test verifier read past; the writer's own reader takes it. A writer
// without a lease writes no extension line, no epoch in its state and none in its seal entries.
//
// verifies: REQ-AUDIT-236, REQ-SEC-018
func TestTheCheckpointCarriesTheEpochAsAnExtensionLine(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	s := e.replica("replica-a", newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT), testLease).holder(t)
	process(t, s, newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "acme"))

	raw, err := os.ReadFile(filepath.Join(e.logDir(), "checkpoints", "3"))
	if err != nil {
		t.Fatal(err)
	}
	// x/mod's note, with a verifier of the C2SP standard.
	n, err := note.Open(raw, note.VerifierList(newC2SPVerifier(t, e.verifier())))
	if err != nil {
		t.Fatalf("the note does not open with golang.org/x/mod/sumdb/note: %v", err)
	}
	lines := strings.Split(n.Text, "\n")
	if len(lines) != 5 || lines[1] != "3" || lines[3] != "epoch 1" || lines[4] != "" {
		t.Fatalf("the checkpoint text is %q, want the origin, the size, the root and the line epoch 1", n.Text)
	}
	// The reference verifier of the standard, and its parser, which leave the extension as the rest.
	v, err := tdnote.NewECDSAVerifier(e.verifier())
	if err != nil {
		t.Fatal(err)
	}
	if n, err = note.Open(raw, note.VerifierList(v)); err != nil {
		t.Fatalf("the reference verifier refuses it: %v", err)
	}
	var cp tdlog.Checkpoint
	if rest, err := cp.Unmarshal([]byte(n.Text)); err != nil || string(rest) != "epoch 1\n" || cp.Size != 3 {
		t.Fatalf("the reference parser: size %d, rest %q, %v", cp.Size, rest, err)
	}
	// The test verifier, and the writer's own reader.
	e.mustVerify(t)
	if _, _, err := s.readCheckpoint(context.Background(), s.audit, 3); err != nil {
		t.Fatalf("the writer does not read its own checkpoint: %v", err)
	}
	if got := stateEpoch(t, e); got != 1 {
		t.Fatalf("the state names epoch %d, want 1", got)
	}
	if seals := sealEntries(logEntries(t, e.logDir())); len(seals) != 1 || epochOf(seals[0]) != 1 {
		t.Fatal("the seal entry does not name epoch 1")
	}
	// The paths are those of a writer without a lease.
	for _, p := range []string{"checkpoint", "checkpoints/3", "tile/0/000.p/3", "tile/entries/000.p/3"} {
		if _, err := os.Stat(filepath.Join(e.logDir(), filepath.FromSlash(p))); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}

	// A writer without a lease: no extension, no epoch.
	plain := newEnv(t)
	process(t, plain.direct(t), newMessage(t, emitterOf(t, plain), "key.sign", "acme"))
	if ext := checkpointExt(t, plain, "checkpoint"); len(ext) != 0 {
		t.Fatalf("a writer without a lease wrote the extension %q", ext)
	}
	b, err := os.ReadFile(filepath.Join(plain.root, "state", "writer-state"))
	if err != nil || strings.Contains(string(b), "epoch") {
		t.Fatalf("a writer without a lease wrote an epoch in its state: %s %v", b, err)
	}
	if seals := sealEntries(logEntries(t, plain.logDir())); len(seals) != 1 || seals[0]["writer"].(map[string]any)["epoch"] != nil {
		t.Fatal("a writer without a lease wrote an epoch in its seal entry")
	}
}

// The writer reads its own epoch line and no other extension.
//
// verifies: REQ-AUDIT-236
func TestTheWriterReadsOnlyItsOwnEpochLine(t *testing.T) {
	good := string(checkpointBody(testOrigin, 7, [32]byte{7}, 0))
	if _, err := parseCheckpoint(good + "epoch 12\n"); err != nil {
		t.Fatalf("the epoch line is refused: %v", err)
	}
	if got := string(checkpointBody(testOrigin, 7, [32]byte{7}, 12)); got != good+"epoch 12\n" {
		t.Fatalf("the body of epoch 12 is %q", got)
	}
	for _, ext := range []string{"epoch 0\n", "epoch 012\n", "epoch -1\n", "epoch  1\n", "epoch 1\nepoch 2\n", "Epoch 1\n", "epoch 1 \n", "epoch\n", "epoch 18446744073709551616\n"} {
		if _, err := parseCheckpoint(good + ext); err == nil {
			t.Errorf("the extension %q was taken", ext)
		}
	}
}
