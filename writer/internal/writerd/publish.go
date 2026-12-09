package writerd

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"connectrpc.com/connect"

	transportv1alpha1 "github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1"
)

// UsagePublisher is the part of atoom's transport port that the writer calls to republish accepted usage on the consumption stream
// (record 0033): Emit. The generated client of the port (transportv1alpha1connect.TransportServiceClient), over the emit socket of a
// driver beside the process or atoom's in-process transport to a driver linked in it, is one. The message id of an Emit is the usage
// event's id, which atoom's NATS driver sets as the header Nats-Msg-Id, so the stream drops a repeat inside its duplicate window.
type UsagePublisher interface {
	Emit(ctx context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error)
}

// owes says whether the state lists the stored message as one whose usage events are not yet known to be published (record 0033), and
// this process has not published them since.
func (s *Server) owes(uid string) bool {
	return !s.published[uid] && slices.Contains(s.state.doc.UsageToPublish, uid)
}

// owing are the ids of the messages of a group that carry usage events: the ids that the put which stores the group lists as owing a
// publication. None when no consumption stream is configured, so a writer without one never writes the field.
func (s *Server) owing(part []accepted) []string {
	if s.pub == nil {
		return nil
	}
	var out []string
	for _, a := range part {
		if len(a.usage) > 0 {
			out = append(out, a.info.uid)
		}
	}
	return out
}

// publishUsage puts the usage events of the messages on the consumption stream, in clear and as the emitter built them, each under its
// event id, and waits until the stream has taken each (record 0033). The events of one message go in order. It is called after the
// state, the checkpoints and the pointers of the batch are durable and before the batch is acknowledged, for the messages the batch
// stored and for the repeats that the state lists as owing a publication. A failure returns the batch: the transport delivers it
// again, and the repeats that were not published are published then. The ids of the messages whose events are all on the stream are
// remembered in s.published, for the next put of the state to drop from its list.
func (s *Server) publishUsage(ctx context.Context, ms []accepted) error {
	published := 0
	for _, a := range ms {
		for _, ev := range a.usage {
			req := &transportv1alpha1.EmitRequest{Message: &transportv1alpha1.Message{Id: ev.id, Payload: ev.raw}, Blocking: true}
			if _, err := s.pub.Emit(ctx, connect.NewRequest(req)); err != nil {
				slog.Error("the consumption stream did not take a usage event; the batch is delivered again", "uid", bounded(a.info.uid), "published", published)
				return fmt.Errorf("the consumption stream did not take usage event %d of a message: %w", published, err)
			}
			published++
		}
		if len(a.usage) > 0 {
			s.published[a.info.uid] = true
		}
	}
	return nil
}
