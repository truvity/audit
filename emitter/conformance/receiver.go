package conformance

import (
	"bytes"
	"context"
	"fmt"

	"connectrpc.com/connect"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// releaseCase holds the block to the library for an event that names its release (record 0052).
func releaseCase(ctx context.Context, k *Kit) error {
	p := metered(nil)
	p.msg.Release, p.ev.Release = "2.3.4", "2.3.4"
	if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
		return fmt.Errorf("a release of the event's own: %w", err)
	}
	if err := k.sameAsLibrary(ctx, "a release of the event's own", p.ev, true); err != nil {
		return err
	}
	bad := metered(nil).msg
	bad.Release = "v2.3.4"
	_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: bad}))
	if e := refused("a release that is no semantic version", err, connect.CodeInvalidArgument, "schema", "release"); e != nil {
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}

// callerLostCase holds the block to the library for a caller's count of lost facts (record 0052): an emit call takes it, and
// BuildMessage refuses it.
func callerLostCase(ctx context.Context, k *Kit) error {
	with := func(total int64) *pb.CallerLost {
		return &pb.CallerLost{Process: "0123456789abcdef", Total: total, Since: Time.UnixMilli()}
	}
	p := plain()
	p.msg.CallerLost = with(3)
	p.ev.CallerLost = &emitter.CallerLost{Process: "0123456789abcdef", Total: 3, Since: Time.UnixMilli()}
	if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
		return fmt.Errorf("a caller's count: %w", err)
	}
	got, err := k.sentOne()
	if err != nil {
		return fmt.Errorf("a caller's count: %w", err)
	}
	// The library's Message takes no count, so the record is the reference.
	want, _, err := k.ref.Record(ctx, p.ev)
	if err != nil {
		return fmt.Errorf("the library refuses the event the kit built: %w", err)
	}
	if !bytes.Equal(got.Payload, want) {
		return fmt.Errorf("a caller's count: the payload differs from the library's:\n got  %s\n want %s", got.Payload, want)
	}
	_, err = k.Client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: p.msg}))
	if e := refused("BuildMessage with a caller's count", err, connect.CodeFailedPrecondition, "call", "caller_lost"); e != nil {
		return e
	}
	zero := plain().msg
	zero.CallerLost = with(0)
	_, err = k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: zero}))
	if e := refused("a total of zero", err, connect.CodeInvalidArgument, "schema", "caller_lost.total"); e != nil {
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}

// correlationCase holds the block to the library for an event that names its correlation id: it is the record's, and one that is
// not of the form is refused.
func correlationCase(ctx context.Context, k *Kit) error {
	p := metered(nil)
	p.msg.CorrelationId, p.ev.CorrelationID = "order-1234_A", "order-1234_A"
	if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
		return fmt.Errorf("a correlation id of the event's own: %w", err)
	}
	if err := k.sameAsLibrary(ctx, "a correlation id of the event's own", p.ev, true); err != nil {
		return err
	}
	bad := metered(nil).msg
	bad.CorrelationId = "order 1234"
	_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: bad}))
	if e := refused("a correlation id that is not of the form", err, connect.CodeInvalidArgument, "schema", "correlation_id"); e != nil {
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}
