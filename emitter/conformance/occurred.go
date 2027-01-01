package conformance

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// late is a metered event of an action at the time at, built later: the same event as the message and as the Go value.
func late(at time.Time) pair {
	p := metered(nil)
	id := emitter.NewUUIDv7(at)
	p.msg.MessageId, p.ev.MessageID = id, id
	p.msg.OccurredAt, p.ev.OccurredAt = timestamppb.New(at), at
	return p
}

// occurredCase holds the block to the library for an event that carries the time of its action (record 0046).
func occurredCase(ctx context.Context, k *Kit) error {
	p := late(Time.Add(-12 * 24 * time.Hour))
	if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
		return fmt.Errorf("twelve days late: %w", err)
	}
	// The library's message is built at the time of the action, which sameAsLibrary compares byte for byte.
	if err := k.sameAsLibrary(ctx, "twelve days late", p.ev, true); err != nil {
		return err
	}
	noID := late(Time).msg
	noID.MessageId = ""
	otherID := late(Time.Add(-time.Hour)).msg
	otherID.MessageId = newID()
	for _, c := range []struct {
		what          string
		e             *pb.Event
		reason, field string
	}{
		{"a time too far behind", late(Time.Add(-emitter.OccurredAtMaxAge - time.Millisecond)).msg, "occurred_at", "occurred_at.past"},
		{"a time too far ahead", late(Time.Add(emitter.OccurredAtMaxAhead + time.Millisecond)).msg, "occurred_at", "occurred_at.future"},
		{"a time without a message id", noID, "occurred_at", "message_id"},
		{"an id of another time", otherID, "message_id", "message_id.time"},
	} {
		_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: c.e}))
		if e := refused(c.what, err, connect.CodeFailedPrecondition, c.reason, c.field); e != nil {
			return e
		}
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}
