package writerd

import (
	"context"
	"crypto/md5" //nolint:gosec // SQS answers with the MD5 of the body
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/aws"
	awssqs "github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"atoom.id/common/call"
	"atoom.id/socket"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	atoomnats "atoom.id/transport/nats"
	atoomsqs "atoom.id/transport/sqs"
)

// Delivery is at least once (REQ-AUDIT-014). For each at-least-once transport, a message that carries usage is delivered again after
// the writer stored it and before the transport saw the acknowledgement, and the usage log holds exactly one usage record of each of
// its events (plan step 2). Each transport is a real driver of atoom in the process, on a backend in the process: the spool's
// semantics (the fake transport of these tests, which starts again from the oldest unacknowledged message on each stream, as the
// spool does), atoom's transport/nats on a NATS server with JetStream embedded in the test, and atoom's transport/sqs on a FIFO queue
// kept in memory. No test reaches a network.

// driver is one instance of a transport's driver: what the emitter emits to and the writer receives from. A new instance on the same
// backend is the transport after its process restarted.
type driver interface {
	transportv1alpha1connect.TransportServiceHandler
}

// backend makes instances of a driver over one backend.
type backend struct {
	open func(t *testing.T) (driver, func())
}

// lostAck is a transport whose first acknowledgement is lost: the writer has stored its batch, and the transport never sees the ack.
type lostAck struct {
	Transport
	once    sync.Once
	dropped chan struct{}
}

func (l *lostAck) Ack(ctx context.Context, ids []uint64) error {
	lost := false
	l.once.Do(func() { lost = true; close(l.dropped) })
	if lost {
		return errors.New("the acknowledgement was lost")
	}
	return l.Transport.Ack(ctx, ids)
}

// seenAcks counts what the writer acknowledges.
type seenAcks struct {
	Transport
	mu sync.Mutex
	n  int
}

func (s *seenAcks) Ack(ctx context.Context, ids []uint64) error {
	err := s.Transport.Ack(ctx, ids)
	if err == nil {
		s.mu.Lock()
		s.n += len(ids)
		s.mu.Unlock()
	}
	return err
}

func (s *seenAcks) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// clientOf is the writer's Transport over the driver, on atoom's in-process transport, as a driver beside the writer is reached.
func clientOf(t *testing.T, d driver) Transport {
	t.Helper()
	hc, stop := socket.InProcess(transportv1alpha1connect.NewTransportServiceHandler(d))
	t.Cleanup(stop)
	return TransportClient(transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...))
}

// runUntil runs a writer on the transport until done says so, and stops it.
func runUntil(t *testing.T, e *env, tr Transport, what string, done func() bool) {
	t.Helper()
	cfg := e.cfg
	cfg.Transport = tr
	cfg.Sleep = func(ctx context.Context, _ time.Duration) { <-ctx.Done() } // one stream: a failure ends the run here
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() { finished <- s.Run(ctx) }()
	wait(t, what, done)
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the writer did not stop")
	}
}

func testRedelivery(t *testing.T, b backend) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)

	first, closeFirst := b.open(t)
	if _, err := first.Emit(context.Background(), connect.NewRequest(&transportv1alpha1.EmitRequest{
		Message: &transportv1alpha1.Message{Id: m.uid, Payload: m.rec},
	})); err != nil {
		t.Fatal(err)
	}
	lost := &lostAck{Transport: clientOf(t, first), dropped: make(chan struct{})}
	runUntil(t, e, lost, "the writer to store the message and lose its acknowledgement", func() bool {
		select {
		case <-lost.dropped:
			return true
		default:
			return false
		}
	})
	closeFirst()
	if !remembers(t, e, m.uid) || len(usageEntries(t, e)) != 2 {
		t.Fatal("the message was not stored before its acknowledgement was lost")
	}

	// The transport restarts and delivers the message again; the writer drops the repeat and acknowledges it.
	second, closeSecond := b.open(t)
	defer closeSecond()
	acks := &seenAcks{Transport: clientOf(t, second)}
	runUntil(t, e, acks, "the repeat to be acknowledged", func() bool { return acks.count() >= 1 })
	storedOnce(t, e, m, 2)
}

// The spool: a new stream starts again from the oldest message that is not acknowledged.
//
// verifies: REQ-AUDIT-014, REQ-AUDIT-191
func TestARedeliveryOnTheSpoolStoresTheUsageOnce(t *testing.T) {
	spool := newFakeTransport(&events{}, "key@"+testScope)
	testRedelivery(t, backend{open: func(*testing.T) (driver, func()) { return spool, func() {} }})
}

// NATS JetStream through atoom's transport/nats: a durable consumer delivers again a message whose ack wait passed without an
// acknowledgement, to the next instance of the driver.
//
// verifies: REQ-AUDIT-014, REQ-AUDIT-191
func TestARedeliveryOnNATSJetStreamStoresTheUsageOnce(t *testing.T) {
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
	testRedelivery(t, backend{open: func(t *testing.T) (driver, func()) {
		t.Helper()
		nc, err := natsgo.Connect(srv.ClientURL())
		if err != nil {
			t.Fatal(err)
		}
		js, err := jetstream.New(nc)
		if err != nil {
			t.Fatal(err)
		}
		d, err := atoomnats.New(atoomnats.Options{JetStream: js, Stream: "AUDIT", Subject: "audit.example", Consumer: "audit-writer",
			Create: true, AckWait: time.Second, WaitTime: 100 * time.Millisecond, Emitter: "key@" + testScope})
		if err != nil {
			t.Fatal(err)
		}
		return d, nc.Close
	}})
}

// SQS through atoom's transport/sqs: a FIFO queue makes a message that was received and not deleted visible again after its
// visibility timeout, to the next instance of the driver.
//
// verifies: REQ-AUDIT-014, REQ-AUDIT-191
func TestARedeliveryOnSQSStoresTheUsageOnce(t *testing.T) {
	q := &memQueue{}
	testRedelivery(t, backend{open: func(t *testing.T) (driver, func()) {
		t.Helper()
		d, err := sqsDriver(q)
		if err != nil {
			t.Fatal(err)
		}
		return d, func() {}
	}})
}

// sqsDriver is a new instance of atoom's transport/sqs on the queue, with a visibility timeout of a second.
func sqsDriver(q *memQueue) (*atoomsqs.Service, error) {
	return atoomsqs.New(atoomsqs.Options{SQS: q, QueueURL: "https://queue.example.com/audit.fifo", Emitter: "key@" + testScope,
		ShortPoll: true, VisibilityTimeout: time.Second})
}

// memQueue is a FIFO queue of SQS in memory, the part atoom's driver calls (atoomsqs.API): a send deduplicated by its id, a receive
// that hides what it returns for the visibility timeout under a new receipt handle, and a delete by the current receipt handle.
type memQueue struct {
	mu   sync.Mutex
	next int
	msgs []*memMessage
}

type memMessage struct {
	id, body, dedup, handle string
	attrs                   map[string]sqstypes.MessageAttributeValue
	hiddenUntil             time.Time
}

var _ atoomsqs.API = (*memQueue)(nil)

func (q *memQueue) SendMessage(_ context.Context, in *awssqs.SendMessageInput, _ ...func(*awssqs.Options)) (*awssqs.SendMessageOutput, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	dedup := aws.ToString(in.MessageDeduplicationId)
	if i := slices.IndexFunc(q.msgs, func(m *memMessage) bool { return m.dedup == dedup }); i >= 0 {
		return sent(q.msgs[i].id, in), nil
	}
	q.next++
	m := &memMessage{id: "m-" + strconv.Itoa(q.next), body: aws.ToString(in.MessageBody), dedup: dedup, attrs: in.MessageAttributes}
	q.msgs = append(q.msgs, m)
	return sent(m.id, in), nil
}

// sent is the answer of SQS to a send: atoom's driver takes it as stored only with a message id and the MD5 of the body.
func sent(id string, in *awssqs.SendMessageInput) *awssqs.SendMessageOutput {
	sum := md5.Sum([]byte(aws.ToString(in.MessageBody))) //nolint:gosec // SQS answers with the MD5 of the body
	return &awssqs.SendMessageOutput{MessageId: aws.String(id), MD5OfMessageBody: aws.String(hex.EncodeToString(sum[:]))}
}

func (q *memQueue) ReceiveMessage(_ context.Context, in *awssqs.ReceiveMessageInput, _ ...func(*awssqs.Options)) (*awssqs.ReceiveMessageOutput, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	hide := time.Duration(in.VisibilityTimeout) * time.Second
	if hide == 0 {
		hide = 30 * time.Second
	}
	out := &awssqs.ReceiveMessageOutput{}
	for _, m := range q.msgs {
		if len(out.Messages) >= int(max(in.MaxNumberOfMessages, 1)) || now.Before(m.hiddenUntil) {
			break // FIFO: nothing after a message that is in flight
		}
		h := make([]byte, 8)
		_, _ = rand.Read(h)
		m.handle, m.hiddenUntil = hex.EncodeToString(h), now.Add(hide)
		out.Messages = append(out.Messages, sqstypes.Message{MessageId: aws.String(m.id), Body: aws.String(m.body),
			ReceiptHandle: aws.String(m.handle), MessageAttributes: m.attrs})
	}
	return out, nil
}

func (q *memQueue) DeleteMessageBatch(_ context.Context, in *awssqs.DeleteMessageBatchInput, _ ...func(*awssqs.Options)) (*awssqs.DeleteMessageBatchOutput, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := &awssqs.DeleteMessageBatchOutput{}
	for _, en := range in.Entries {
		h := aws.ToString(en.ReceiptHandle)
		i := slices.IndexFunc(q.msgs, func(m *memMessage) bool { return m.handle == h })
		if i < 0 {
			out.Failed = append(out.Failed, sqstypes.BatchResultErrorEntry{Id: en.Id, Code: aws.String("ReceiptHandleIsInvalid")})
			continue
		}
		q.msgs = slices.Delete(q.msgs, i, i+1)
		out.Successful = append(out.Successful, sqstypes.DeleteMessageBatchResultEntry{Id: en.Id})
	}
	return out, nil
}
