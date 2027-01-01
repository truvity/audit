package emitterblock_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"atoom.id/common/refusal"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/conformance"
	"github.com/truvity/audit/emitter/emitterblock"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// A time of the action that is given and is no time, or is the zero time of Go, is refused as a time far from the message id, and is
// never read as none given. The library of the other language answers the same.
//
// verifies: REQ-AUDIT-337
func TestAGivenTimeThatIsNoTimeIsRefused(t *testing.T) {
	sink := &conformance.Sink{}
	cfg, err := conformance.Config(sink)
	if err != nil {
		t.Fatal(err)
	}
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	block, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: emitterblock.AllowAll()})
	if err != nil {
		t.Fatal(err)
	}
	client, stop := block.InProcess()
	defer stop()
	id := emitter.NewUUIDv7(cfg.Now())
	for name, at := range map[string]*timestamppb.Timestamp{
		"the zero time":            {Seconds: -62135596800},
		"before the first year":    {Seconds: -62135596801},
		"nanos below zero":         {Seconds: 1, Nanos: -1},
		"nanos of a second":        {Seconds: 1, Nanos: 1_000_000_000},
		"after the year 9999":      {Seconds: 253402300800},
		"invalid, read as no time": {Seconds: -62135596801, Nanos: 1_000_000_000},
	} {
		for _, tc := range []struct{ id, reason, path string }{
			{"", "occurred_at", "message_id"},
			{id, "message_id", "message_id.time"},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := client.BuildMessage(context.Background(), connect.NewRequest(&pb.BuildMessageRequest{Event: &pb.Event{
					Action: &pb.Action{Name: conformance.ActionCall, ClassUid: 6003, ActivityId: 99, ActivityName: "Call"},
					Status: pb.Status_STATUS_SUCCESS, Caller: "signer", Operation: "read", MessageId: tc.id, OccurredAt: at,
				}}))
				r, _ := refusal.Reason(err)
				p, _ := refusal.FieldPath(err)
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || r != tc.reason || p != tc.path {
					t.Fatalf("refused with %v %q at %q (%v), want %s at %s", connect.CodeOf(err), r, p, err, tc.reason, tc.path)
				}
			})
		}
	}
}
