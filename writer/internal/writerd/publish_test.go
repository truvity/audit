package writerd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/truvity/atoom/common/call"
	"github.com/truvity/atoom/socket"
	transportv1alpha1 "github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1"
	"github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	atoomnats "github.com/truvity/atoom/transport/nats"
)

// The consumption stream (record 0033): the writer republishes each usage event of a message it stored, in clear, before it acknowledges
// the message, and keeps in its state the ids that owe a publication so that a crash loses nothing.

// fakeStream is a consumption stream in memory: it keeps what was published, in order, and can refuse the nth publication.
type fakeStream struct {
	ev     *events
	mu     sync.Mutex
	msgs   []*transportv1alpha1.Message
	calls  int
	failOn int // the 1-based number of the call to refuse, once; zero never
	failed bool
}

func (f *fakeStream) Emit(_ context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failOn == f.calls && !f.failed {
		f.failed = true
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the stream is down"))
	}
	if !req.Msg.GetBlocking() {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the writer must wait for the stream"))
	}
	f.msgs = append(f.msgs, req.Msg.GetMessage())
	f.ev.add("stream.emit:%s", req.Msg.GetMessage().GetId())
	return connect.NewResponse(&transportv1alpha1.EmitResponse{}), nil
}

func (f *fakeStream) ids() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.msgs {
		out = append(out, m.GetId())
	}
	return out
}

// streaming gives the environment a consumption stream.
func (e *env) streaming() *fakeStream {
	st := &fakeStream{ev: e.ev}
	e.cfg.UsagePublisher = st
	return st
}

func idsOf(m message, n int) []string {
	var out []string
	for i := range n {
		out = append(out, m.uid+"/"+string(rune('0'+i)))
	}
	return out
}

// A stored message puts each of its usage events on the stream, byte for byte as the emitter built it, under the event's id, in order,
// after the state and the checkpoints are durable and before the acknowledgement. A message without usage puts nothing.
//
// verifies: REQ-AUDIT-273, REQ-AUDIT-275
func TestAStoredMessagePublishesItsUsageEventsBeforeItIsAcknowledged(t *testing.T) {
	e := newEnv(t)
	e.metered()
	st := e.streaming()
	s := e.direct(t)
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	bare := newMessage(t, emitterOf(t, e), "store.start", "acme")
	process(t, s, m, bare)

	if got, want := st.ids(), idsOf(m, 2); !slices.Equal(got, want) {
		t.Fatalf("published %v, want %v", got, want)
	}
	_, events := split(t, m)
	for i, msg := range st.msgs {
		if string(msg.GetPayload()) != string(events[i]) {
			t.Errorf("event %d was changed on its way to the stream", i)
		}
	}
	// The order of the batch: the state, the checkpoints, the publication, the acknowledgement.
	all := e.ev.all()
	lastPut, firstEmit, ack := -1, -1, -1
	for i, l := range all {
		switch {
		case strings.HasPrefix(l, "blob.put:") && firstEmit < 0:
			lastPut = i
		case strings.HasPrefix(l, "stream.emit:") && firstEmit < 0:
			firstEmit = i
		case strings.HasPrefix(l, "transport.ack:") && ack < 0:
			ack = i
		}
	}
	if lastPut < 0 || lastPut >= firstEmit || firstEmit >= ack {
		t.Fatalf("put %d, publication %d, acknowledgement %d in %v", lastPut, firstEmit, ack, all)
	}
	if got := readState(t, e).UsageToPublish; !slices.Equal(got, []string{m.uid}) {
		t.Fatalf("the state lists %v as owing a publication, want the message with usage alone", got)
	}
}

// Without a consumption stream the writer publishes nothing and writes no field: its state is what it was.
//
// verifies: REQ-AUDIT-273
func TestAWriterWithoutAConsumptionStreamPublishesNothingAndKeepsTheStateAsItWas(t *testing.T) {
	e := newEnv(t)
	e.metered()
	s := e.direct(t)
	process(t, s, usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...))
	if got := readState(t, e).UsageToPublish; len(got) != 0 {
		t.Fatalf("the state lists %v", got)
	}
	if n := len(e.ev.all()); n == 0 {
		t.Fatal("no event at all: the fakes saw nothing")
	}
	for _, l := range e.ev.all() {
		if strings.HasPrefix(l, "stream.emit:") {
			t.Fatalf("a writer without a stream published: %s", l)
		}
	}
}

// A consumption stream needs a usage log.
func TestAConsumptionStreamNeedsAUsageLog(t *testing.T) {
	e := newEnv(t)
	e.metered()
	e.streaming()
	e.docs.log.Logs = e.docs.log.Logs[:1]
	if err := e.writer().Init(context.Background()); err == nil || !strings.Contains(err.Error(), "usage log") {
		t.Fatalf("Init = %v", err)
	}
}

// A message that the writer refuses publishes nothing: not a bad usage part, not an undeclared meter.
//
// verifies: REQ-AUDIT-274
func TestARefusedMessagePublishesNothing(t *testing.T) {
	e := newEnv(t)
	e.metered()
	st := e.streaming()
	s := e.direct(t)
	em := usageEmitter(t)
	bad := withEvent(t, usageMessage(t, em, "acme", nil, twoUses()...), 1, func(ev map[string]any) { ev["type"] = meterOther })
	good := usageMessage(t, em, "acme", nil, twoUses()[0])
	process(t, s, bad, good)
	if got, want := st.ids(), idsOf(good, 1); !slices.Equal(got, want) {
		t.Fatalf("published %v, want only the accepted message's %v", got, want)
	}
	if got := readState(t, e).UsageToPublish; !slices.Equal(got, []string{good.uid}) {
		t.Fatalf("the state lists %v", got)
	}
}

// A held event (record 0029) is on the stream when its message is stored, with the events of the message that were not held; a held
// event whose message is refused when it comes again is voided and never published (record 0030).
//
// verifies: REQ-AUDIT-274
func TestAHeldMessageIsPublishedWhenStoredAndNeverWhenVoided(t *testing.T) {
	crash := func(e *env) *Server {
		s := e.direct(t)
		e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "audit/main/tile/entries") })
		return s
	}
	t.Run("stored", func(t *testing.T) {
		e := newEnv(t)
		e.metered()
		st := e.streaming()
		m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
		if err := crash(e).processBatch(context.Background(), deliveries(m)); !errors.As(err, new(*fatalError)) {
			t.Fatalf("the batch = %v, want a fatal error", err)
		}
		if len(st.ids()) != 0 {
			t.Fatalf("published %v before the record was stored", st.ids())
		}
		process(t, e.direct(t), m)
		if got, want := st.ids(), idsOf(m, 2); !slices.Equal(got, want) {
			t.Fatalf("published %v, want both events %v", got, want)
		}
	})
	t.Run("voided", func(t *testing.T) {
		e := newEnv(t)
		e.metered()
		st := e.streaming()
		m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
		if err := crash(e).processBatch(context.Background(), deliveries(m)); !errors.As(err, new(*fatalError)) {
			t.Fatalf("the batch = %v, want a fatal error", err)
		}
		e.docs.cat = openCatalogue("0.0.0", "store.start") // the action is no longer in the catalogue
		process(t, e.direct(t), m)
		if len(st.ids()) != 0 {
			t.Fatalf("published %v for a voided message", st.ids())
		}
		if got := readState(t, e).UsageToPublish; len(got) != 0 {
			t.Fatalf("the state lists %v", got)
		}
	})
}

// A stream that does not take an event leaves the batch unacknowledged. The message comes again, as a repeat that the state lists, and
// its events are published; the events that were already on the stream are published again, which the stream's dedup by event id and the
// consumers' idempotency absorb. Then nothing is listed or published any more for it.
//
// verifies: REQ-AUDIT-275, REQ-AUDIT-276
func TestAStreamThatRefusesAnEventStopsTheAcknowledgementAndTheRepeatIsPublished(t *testing.T) {
	e := newEnv(t)
	e.metered()
	st := e.streaming()
	st.failOn = 2 // the second event of the message
	s := e.direct(t)
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)

	batch := deliveries(m)
	if err := s.processBatch(context.Background(), batch); err == nil {
		t.Fatal("the batch was taken although the stream refused an event")
	}
	if n := e.tr.ackedCount(); n != 0 {
		t.Fatalf("%d messages acknowledged although the stream did not take them", n)
	}
	var fatal *fatalError
	if err := s.processBatch(context.Background(), deliveries(m)); err != nil && errors.As(err, &fatal) {
		t.Fatalf("the repeat: %v", err)
	}
	// The first event was published by the failed attempt and again by the repeat; the second once.
	if got, want := st.ids(), []string{m.uid + "/0", m.uid + "/0", m.uid + "/1"}; !slices.Equal(got, want) {
		t.Fatalf("published %v, want %v", got, want)
	}
	if n := e.tr.ackedCount(); n != 1 {
		t.Fatalf("%d acknowledged, want the repeat's", n)
	}
	storedOnce(t, e, m, 2) // one record and each usage event once in the logs

	// The same message again, with nothing owing: dropped, and nothing published.
	process(t, s, m)
	if n := len(st.ids()); n != 3 {
		t.Fatalf("a repeat of a published message was published: %v", st.ids())
	}
}

// A crash between the put of the state and the publication: a new start reads the state, the transport delivers the message again, and
// the events are published. A repeat of a message the state does not list is not.
//
// verifies: REQ-AUDIT-276
func TestACrashAfterThePutLosesNothingOnTheStream(t *testing.T) {
	e := newEnv(t)
	e.metered()
	st := e.streaming()
	st.failOn = 1
	s := e.direct(t)
	em := usageEmitter(t)
	a := usageMessage(t, em, "acme", nil, twoUses()...)
	if err := s.processBatch(context.Background(), deliveries(a)); err == nil {
		t.Fatal("the batch was taken although the stream refused")
	}
	if len(st.ids()) != 0 {
		t.Fatalf("published %v before the crash", st.ids())
	}

	// The process dies. A new writer reads the state and the message is delivered again.
	s2 := e.direct(t)
	if !s2.owes(a.uid) {
		t.Fatal("the state does not list the message that owes a publication")
	}
	process(t, s2, a)
	if got, want := st.ids(), idsOf(a, 2); !slices.Equal(got, want) {
		t.Fatalf("published %v, want %v", got, want)
	}

	// A message that was stored and published, then delivered again by a stale redelivery after a later put: not published again.
	b := usageMessage(t, em, "acme", nil, twoUses()[0])
	process(t, s2, b)
	if got := readState(t, e).UsageToPublish; !slices.Equal(got, []string{b.uid}) {
		t.Fatalf("the put of the next batch left %v listed, want only the new message", got)
	}
	before := len(st.ids())
	process(t, s2, a)
	if len(st.ids()) != before {
		t.Fatalf("a repeat that owed nothing was published: %v", st.ids()[before:])
	}
}

// The ids that a restart leaves in the list are harmless: they are dropped with the window, and the repeat of one is published again.
func TestAnIDLeftInTheListByARestartIsPublishedAgainIfItsMessageComes(t *testing.T) {
	e := newEnv(t)
	e.metered()
	st := e.streaming()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	process(t, e.direct(t), m) // published and acknowledged; the id is still listed, as no later put dropped it
	s := e.direct(t)           // a restart
	if !s.owes(m.uid) {
		t.Fatal("the id is not listed after a restart")
	}
	process(t, s, m)
	if got, want := st.ids(), append(idsOf(m, 2), idsOf(m, 2)...); !slices.Equal(got, want) {
		t.Fatalf("published %v, want %v", got, want)
	}
}

// On a real JetStream through atoom's transport/nats: the writer reads the audit stream and publishes the events to the usage stream
// with Nats-Msg-Id the event's id. A batch stored with its acknowledgement lost is delivered again, and its events are published
// again, and the usage stream holds each event once.
//
// verifies: REQ-AUDIT-273, REQ-AUDIT-276
func TestTheConsumptionStreamOnJetStreamHoldsEachEventOnceAfterARedelivery(t *testing.T) {
	srv, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, JetStream: true,
		StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("the NATS server did not come up")
	}
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })
	nc, err := natsgo.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	open := func(role atoomnats.Role, stream, subject, consumer, emitter string) driver {
		d, err := atoomnats.New(atoomnats.Options{JetStream: js, Role: role, Stream: stream, Subject: subject, Consumer: consumer,
			Create: true, AckWait: time.Second, WaitTime: 100 * time.Millisecond, Emitter: emitter})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	hc := func(d driver) transportv1alpha1connect.TransportServiceClient {
		c, stop := socket.InProcess(transportv1alpha1connect.NewTransportServiceHandler(d))
		t.Cleanup(stop)
		return transportv1alpha1connect.NewTransportServiceClient(c, "http://transport", call.ClientOptions()...)
	}

	e := newEnv(t)
	e.metered()
	auditSide := open(atoomnats.RoleBoth, "AUDIT", "example.audit.example", "audit-writer", "key@"+testScope)
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	if _, err := hc(auditSide).Emit(context.Background(), connect.NewRequest(&transportv1alpha1.EmitRequest{
		Message: &transportv1alpha1.Message{Id: m.uid, Payload: m.rec},
	})); err != nil {
		t.Fatal(err)
	}
	usageSide := open(atoomnats.RoleBoth, "USAGE", "example.usage.example", "usage-publisher", "audit-writer")
	counted := &countingStream{UsagePublisher: hc(usageSide)}
	e.cfg.UsagePublisher = counted

	lost := &lostAck{Transport: TransportClient(hc(auditSide)), dropped: make(chan struct{})}
	runUntil(t, e, lost, "the writer to store the message and lose its acknowledgement", func() bool {
		select {
		case <-lost.dropped:
			return true
		default:
			return false
		}
	})
	acks := &seenAcks{Transport: TransportClient(hc(open(atoomnats.RoleBoth, "AUDIT", "example.audit.example", "audit-writer", "key@"+testScope)))}
	runUntil(t, e, acks, "the repeat to be acknowledged", func() bool { return acks.count() >= 1 })
	storedOnce(t, e, m, 2)

	info, err := mustStream(t, js, "USAGE").Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n := counted.n.Load(); n != 4 {
		t.Fatalf("%d publications, want 4: the batch, and its repeat once more", n)
	}
	if info.State.Msgs != 2 {
		t.Fatalf("the usage stream holds %d messages, want each event once (2) although the batch was published twice", info.State.Msgs)
	}
}

// countingStream counts the publications that go through it.
type countingStream struct {
	UsagePublisher
	n atomic.Int32
}

func (c *countingStream) Emit(ctx context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	c.n.Add(1)
	return c.UsagePublisher.Emit(ctx, req)
}

func mustStream(t *testing.T, js jetstream.JetStream, name string) jetstream.Stream {
	t.Helper()
	s, err := js.Stream(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
