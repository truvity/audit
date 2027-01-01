package conformance

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// The ready pseudonyms of the kit: of the month of its clock (Time), of the month before and of two months before.
const (
	readyThisMonth = "p1.202612.AAECAwQFBgcICQoLDA0ODw"
	readyLastMonth = "p1.202611.AAECAwQFBgcICQoLDA0ODw"
	readyOlder     = "p1.202610.AAECAwQFBgcICQoLDA0ODw"
)

// ready is an event with a ready pseudonym in place of the identifier, as the message and as the Go value.
func ready(pseudonym string) pair {
	p := rich()
	p.msg.Subject = &pb.Subject{Tenant: "acme", Kind: "person", Pseudonym: pseudonym}
	p.ev.Subject = &emitter.Subject{Tenant: "acme", Kind: "person", Pseudonym: pseudonym}
	return p
}

// pseudonymCase holds the block to the library for a subject that carries a ready pseudonym (record 0054).
func pseudonymCase(ctx context.Context, k *Kit) error {
	repair := ready(readyLastMonth)
	original := emitter.NewUUIDv7(Time.Add(-30 * 24 * time.Hour))
	repair.msg.OriginalId, repair.ev.OriginalID = original, original
	for what, p := range map[string]pair{"a ready pseudonym": ready(readyThisMonth), "a repair with the old month": repair} {
		if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if err := k.sameAsLibrary(ctx, what, p.ev, false); err != nil {
			return err
		}
		res, err := k.Client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: p.msg}))
		if err != nil {
			return fmt.Errorf("%s: BuildMessage: %w", what, err)
		}
		payload, _, err := k.want(ctx, p.ev)
		if err != nil {
			return err
		}
		if string(res.Msg.GetPayload()) != string(payload) {
			return fmt.Errorf("%s: BuildMessage: the message is not the library's", what)
		}
	}
	subject := func(s *pb.Subject) *pb.Event {
		e := rich().msg
		e.Subject = s
		return e
	}
	old := ready(readyOlder).msg
	old.OriginalId = original
	for _, c := range []struct {
		what  string
		e     *pb.Event
		field string
	}{
		{"both a value and a pseudonym", subject(&pb.Subject{Kind: "person", Value: "user-1", Pseudonym: readyThisMonth}), "subject"},
		{"neither a value nor a pseudonym", subject(&pb.Subject{Kind: "person"}), "subject"},
		{"a pseudonym without a kind", subject(&pb.Subject{Pseudonym: readyThisMonth}), "subject.kind"},
		{"a pseudonym that is not of the form", subject(&pb.Subject{Kind: "person", Pseudonym: "user-1"}), "subject.pseudonym"},
		{"a pseudonym whose last character no 16 bytes give", subject(&pb.Subject{Kind: "person", Pseudonym: "p1.202612.AAECAwQFBgcICQoLDA0ODx"}), "subject.pseudonym"},
		{"a pseudonym of another month", ready(readyLastMonth).msg, "subject.pseudonym"},
		{"a repair with a month that is neither", old, "subject.pseudonym"},
	} {
		_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: c.e}))
		if e := refused(c.what, err, connect.CodeInvalidArgument, "schema", c.field); e != nil {
			return e
		}
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}
