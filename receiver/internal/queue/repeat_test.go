package queue

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"atoom.id/common/refusal"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
)

// fake is a transport that does what the next step says, and keeps what it was sent.
type fake struct {
	transportv1alpha1connect.TransportServiceClient
	steps []func(context.Context) error
	sent  [][]byte
}

func (f *fake) Emit(ctx context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	raw, err := proto.Marshal(req.Msg)
	if err != nil {
		return nil, err
	}
	f.sent = append(f.sent, raw)
	step := f.steps[0]
	if len(f.steps) > 1 {
		f.steps = f.steps[1:]
	}
	if err := step(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&transportv1alpha1.EmitResponse{}), nil
}

func fails(err error) func(context.Context) error { return func(context.Context) error { return err } }

func succeeds(context.Context) error { return nil }

var engine = refusal.New(connect.CodeUnavailable, "engine", "")

func send(ctx context.Context, t *testing.T, f *fake, renewal func() <-chan struct{}) error {
	t.Helper()
	if renewal == nil {
		never := make(chan struct{})
		renewal = func() <-chan struct{} { return never }
	}
	return emitThrough(ctx, &repeater{TransportServiceClient: f, renewal: renewal, up: func() bool { return true }})
}

func emitThrough(ctx context.Context, r *repeater) error {
	_, err := r.Emit(ctx, connect.NewRequest(&transportv1alpha1.EmitRequest{
		Message: &transportv1alpha1.Message{Id: "id-1", Payload: []byte("{}")},
	}))
	return err
}

func within(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func wants(t *testing.T, err error, code connect.Code, reason string) {
	t.Helper()
	got, _ := refusal.Reason(err)
	if err == nil || connect.CodeOf(err) != code || got != reason {
		t.Fatalf("%v (reason %q), want %s %s", err, got, code, reason)
	}
}

func TestEveryRepeatIsTheSameBytesAndBlocking(t *testing.T) {
	f := &fake{steps: []func(context.Context) error{fails(engine), fails(errors.New("other")), succeeds}}
	if err := send(within(t, patience), t, f, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 3 || !slices.Equal(f.sent[0], f.sent[1]) || !slices.Equal(f.sent[0], f.sent[2]) {
		t.Fatalf("%d sends", len(f.sent))
	}
	sent := &transportv1alpha1.EmitRequest{}
	if err := proto.Unmarshal(f.sent[0], sent); err != nil {
		t.Fatal(err)
	}
	if !sent.GetBlocking() || sent.GetMessage().GetId() != "id-1" {
		t.Errorf("%v", sent)
	}
}

// While the connection is down nothing is sent, and the call is sent once it is up.
func TestNothingIsSentWhileTheConnectionIsDown(t *testing.T) {
	never := make(chan struct{})
	renewal := func() <-chan struct{} { return never }
	f := &fake{steps: []func(context.Context) error{succeeds}}
	down := &repeater{TransportServiceClient: f, renewal: renewal, up: func() bool { return false }}
	wants(t, emitThrough(within(t, 300*time.Millisecond), down), connect.CodeUnavailable, "upstream")
	if len(f.sent) != 0 {
		t.Fatalf("%d sends while down", len(f.sent))
	}
	asked := 0
	back := &repeater{TransportServiceClient: f, renewal: renewal, up: func() bool { asked++; return asked > 2 }}
	if err := emitThrough(within(t, patience), back); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 1 {
		t.Errorf("%d sends", len(f.sent))
	}
}

// A send whose connection is made anew while it waits is ended and sent again.
func TestARenewedConnectionSendsAgain(t *testing.T) {
	first, later := make(chan struct{}), make(chan struct{})
	current := first
	f := &fake{steps: []func(context.Context) error{
		func(ctx context.Context) error {
			current = later
			close(first)
			<-ctx.Done()
			return ctx.Err()
		},
		succeeds,
	}}
	if err := send(within(t, patience), t, f, func() <-chan struct{} { return current }); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 2 {
		t.Errorf("%d sends", len(f.sent))
	}
}

func TestTheAnswersOfAFailure(t *testing.T) {
	// bound passes as it is, once.
	bound := &fake{steps: []func(context.Context) error{fails(refusal.New(connect.CodeInvalidArgument, "bound", "message"))}}
	wants(t, send(within(t, patience), t, bound, nil), connect.CodeInvalidArgument, "bound")
	if len(bound.sent) != 1 {
		t.Errorf("%d sends", len(bound.sent))
	}
	// Every other failure is no answer, tried until the time is over: 50, 100, then 200 ms apart.
	down := &fake{steps: []func(context.Context) error{fails(engine)}}
	wants(t, send(within(t, time.Second), t, down, nil), connect.CodeUnavailable, "upstream")
	if n := len(down.sent); n < 2 || n > 7 {
		t.Errorf("%d sends in a second", n)
	}
	// A time that passes while the first send waits.
	slow := &fake{steps: []func(context.Context) error{func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}}
	wants(t, send(within(t, 50*time.Millisecond), t, slow, nil), connect.CodeDeadlineExceeded, "deadline")
	// A caller that goes away.
	ctx, cancel := context.WithCancel(context.Background())
	gone := &fake{steps: []func(context.Context) error{func(context.Context) error { cancel(); return context.Canceled }}}
	wants(t, send(ctx, t, gone, nil), connect.CodeCanceled, "canceled")
}

// The wait between two attempts to connect is short, and longer after a time without success.
func TestTheWaitBetweenAttempts(t *testing.T) {
	q := &Queue{}
	for attempt := 1; attempt <= 3; attempt++ {
		if d := q.delay(attempt); d < reconnectWait || d >= reconnectWait+reconnectJitter {
			t.Errorf("attempt %d: %s", attempt, d)
		}
	}
	q.since = time.Now().Add(-slowAfter - time.Second)
	if d := q.delay(4); d < slowWait || d >= slowWait+reconnectJitter {
		t.Errorf("after %s: %s", slowAfter, d)
	}
	if d := q.delay(1); d >= slowWait {
		t.Errorf("a connection lost anew: %s", d)
	}
}
