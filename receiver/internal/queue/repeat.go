package queue

import (
	"context"
	"errors"
	"maps"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"

	"github.com/truvity/audit/emitter/emitterblock"
)

const (
	// A failed send is tried again after firstWait, then twice as long each time, up to lastWait.
	firstWait = 50 * time.Millisecond
	lastWait  = 200 * time.Millisecond
	// unboundedCall is the time of a call that brings none, so that no call is tried for ever.
	unboundedCall = 5 * time.Second
	// reasonBound is the driver's refusal of a message that is too large: the message is wrong, and no repeat helps.
	reasonBound = "bound"
)

// repeater is the wrapper of the transport's Emit. Within the caller's time it sends the same message, the same id and the same
// bytes, again: at once when the connection was made anew while an answer was awaited, and after a short wait when the send failed.
// The stream drops a second message with the same id, and the writer stores an id once, so a repeat makes no second record. It does
// not repeat on a timer while the connection is good: a slow queue would get more load when it can bear least. While the connection
// is down it sends nothing and waits: the client would refuse the publish (queue.go), nats.go 1.55.0 keeps an entry of its request map
// for each refused one until the connection is closed, and the driver writes a log line for it.
//
// Every message is sent as blocking, so that success means that the queue holds it, whatever the driver. A failure says one of three
// things: the message is too large (bound), or there was no answer (unavailable with the reason upstream, or the caller's deadline or
// cancel). The driver's own reason, engine, is one a product does not know, and it would keep its row for an hour.
type repeater struct {
	transportv1alpha1connect.TransportServiceClient
	renewal func() <-chan struct{}
	up      func() bool // whether the connection is up now
}

func (r *repeater) Emit(ctx context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, unboundedCall)
		defer cancel()
	}
	msg := &transportv1alpha1.EmitRequest{Message: req.Msg.GetMessage(), Blocking: true}
	wait := firstWait
	var failed error // why the last whole send failed
	for {
		renewed := r.renewal()
		if r.up() {
			res, err := r.send(ctx, renewed, msg, req)
			switch {
			case err == nil:
				return res, nil
			case ctx.Err() != nil || connect.CodeOf(err) == connect.CodeDeadlineExceeded:
				return nil, ended(ctx, failed)
			case closed(renewed):
				// The connection was made anew since the send began: the answer may be lost, so the same bytes go again at once.
				wait = firstWait
				continue
			}
			if reason, ok := refusal.Reason(err); ok && reason == reasonBound {
				return nil, err
			}
		}
		failed = refusal.New(connect.CodeUnavailable, emitterblock.ReasonUpstream, "")
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ended(ctx, failed)
		case <-renewed:
			wait = firstWait
		case <-timer.C:
			wait = min(2*wait, lastWait)
		}
		timer.Stop()
	}
}

// send sends once. The wait for the answer ends when the connection is made anew.
func (r *repeater) send(ctx context.Context, renewed <-chan struct{}, msg *transportv1alpha1.EmitRequest,
	from *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	attempt, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-renewed:
			cancel()
		case <-attempt.Done():
		}
	}()
	out := connect.NewRequest(msg)
	maps.Copy(out.Header(), from.Header())
	return r.TransportServiceClient.Emit(attempt, out)
}

// ended is the answer of a call whose time is over or whose caller went away: what failed last, and else that.
func ended(ctx context.Context, failed error) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return refusal.New(connect.CodeCanceled, emitterblock.ReasonCanceled, "")
	case failed != nil:
		return failed
	}
	return refusal.New(connect.CodeDeadlineExceeded, emitterblock.ReasonDeadline, "")
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
