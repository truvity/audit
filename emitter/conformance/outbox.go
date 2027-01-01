package conformance

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// idAt is a UUIDv7 of exactly the millisecond of at. emitter.NewUUIDv7 does not go back within a minute, so a boundary of a
// millisecond needs an id of the kit's own.
func idAt(at time.Time) string {
	ms := at.UnixMilli()
	return fmt.Sprintf("%08x-%04x-7000-8000-000000000000", ms>>16, ms&0xffff)
}

// tooOldCase holds SendMessage to the age of the message id (record 0050): 13 days behind the clock is sent, a millisecond more is
// refused with the reason too_old.
func tooOldCase(ctx context.Context, k *Kit) error {
	p := late(Time.Add(-emitter.OccurredAtMaxAge))
	res, err := k.Client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: p.msg}))
	if err != nil {
		return fmt.Errorf("BuildMessage: %w", err)
	}
	send := func(id string) error {
		_, err := k.Client.SendMessage(ctx, connect.NewRequest(&pb.SendMessageRequest{Id: id, Payload: res.Msg.GetPayload()}))
		return err
	}
	if err := send(res.Msg.GetMessageId()); err != nil {
		return fmt.Errorf("13 days old: %w", err)
	}
	if _, err := k.sentOne(); err != nil {
		return fmt.Errorf("13 days old: %w", err)
	}
	// The age is in the id, so the payload need not be the id's.
	err = send(idAt(Time.Add(-emitter.OccurredAtMaxAge - time.Millisecond)))
	if e := refused("13 days and 1 ms old", err, connect.CodeFailedPrecondition, "too_old", "message_id.time"); e != nil {
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}

// originalCase holds the block to the library for a repair, an event with an original_id (record 0050).
func originalCase(ctx context.Context, k *Kit) error {
	original := idAt(Time.Add(-20 * 24 * time.Hour))
	repair := func(original string) pair {
		p := metered(nil)
		id := newID()
		p.msg.MessageId, p.ev.MessageID = id, id
		p.msg.OriginalId, p.ev.OriginalID = original, original
		return p
	}
	p := repair(original)
	if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
		return fmt.Errorf("a repair: %w", err)
	}
	if err := k.sameAsLibrary(ctx, "a repair", p.ev, true); err != nil {
		return err
	}
	member := plain().msg
	member.ProductObject = &pb.ProductObject{Members: map[string]*pb.ProductValue{
		"original_id": {Kind: &pb.ProductValue_StringValue{StringValue: original}},
	}}
	notOlder := repair(original).msg
	notOlder.OriginalId = notOlder.MessageId
	for _, c := range []struct {
		what   string
		e      *pb.Event
		code   connect.Code
		reason string
		field  string
	}{
		{"an original id that is not a UUIDv7", repair("order-1234").msg, connect.CodeFailedPrecondition, "original_id", "original_id"},
		{"an original id that is not older", notOlder, connect.CodeFailedPrecondition, "original_id", "original_id.time"},
		{"the member original_id", member, connect.CodeInvalidArgument, "schema", "unmapped.kit.original_id"},
	} {
		_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: c.e}))
		if e := refused(c.what, err, c.code, c.reason, c.field); e != nil {
			return e
		}
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}
