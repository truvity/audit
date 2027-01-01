package emitterblock_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"atoom.id/common/refusal"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/conformance"
	"github.com/truvity/audit/emitter/emitterblock"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// The shared vectors of record 0046 through the contract: the block takes and refuses what the library does.
//
// verifies: REQ-AUDIT-337
func TestOccurredAtVectorsThroughTheBlock(t *testing.T) {
	var f struct {
		NowMS int64 `json:"now_ms"`
		Cases []struct {
			Name         string `json:"name"`
			OccurredAtMS *int64 `json:"occurred_at_ms"`
			MessageID    string `json:"message_id"`
			OK           bool   `json:"ok"`
			RecordTimeMS *int64 `json:"record_time_ms"`
			Reason       string `json:"reason"`
			Path         string `json:"path"`
		} `json:"cases"`
	}
	b, err := os.ReadFile("../vectors/occurred-at-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	sink := &conformance.Sink{}
	cfg, err := conformance.Config(sink)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Now = func() time.Time { return time.UnixMilli(f.NowMS) }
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
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			ev := &pb.Event{
				Action: &pb.Action{Name: conformance.ActionCall, ClassUid: 6003, ActivityId: 99, ActivityName: "Call"},
				Status: pb.Status_STATUS_SUCCESS, Caller: "signer", Operation: "read", MessageId: c.MessageID,
			}
			if c.OccurredAtMS != nil {
				ev.OccurredAt = timestamppb.New(time.UnixMilli(*c.OccurredAtMS))
			}
			res, err := client.BuildMessage(context.Background(), connect.NewRequest(&pb.BuildMessageRequest{Event: ev}))
			if !c.OK {
				r, _ := refusal.Reason(err)
				p, _ := refusal.FieldPath(err)
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || r != c.Reason || p != c.Path {
					t.Fatalf("refused with %v %q at %q (%v), want %s at %s", connect.CodeOf(err), r, p, err, c.Reason, c.Path)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := f.NowMS
			if c.RecordTimeMS != nil {
				want = *c.RecordTimeMS
			}
			var rec struct {
				Time int64 `json:"time"`
			}
			if err := json.NewDecoder(bytes.NewReader(res.Msg.GetPayload())).Decode(&rec); err != nil {
				t.Fatal(err)
			}
			if rec.Time != want {
				t.Fatalf("time = %d, want %d", rec.Time, want)
			}
		})
	}
}
