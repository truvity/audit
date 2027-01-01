package emitter

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// builtAt is a message with one usage event, built by an emitter whose clock is at, and its id: what a product stores in its
// outbox row at the time of its action.
func builtAt(t *testing.T, at time.Time) (id string, payload []byte) {
	t.Helper()
	e := occurredEmitter(t, &fakeTransport{}, &fakeKeys{mac: testMAC()})
	e.now = func() time.Time { return at }
	ev := signEvent
	ev.MessageID = uuidV7(uint64(at.UnixMilli()), 0, [8]byte{})
	ev.Usage = &Usage{CustomerID: "cust-42", ProductID: "example", Uses: []Use{{Meter: "example.requests", Amount: 1}}}
	payload, id, err := e.Message(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return id, payload
}

// relayAt is the relay of an outbox: an emitter whose clock is at.
func relayAt(t *testing.T, at time.Time) (*Emitter, *fakeTransport) {
	t.Helper()
	tr := &fakeTransport{}
	e := occurredEmitter(t, tr, &fakeKeys{mac: testMAC()})
	e.now = func() time.Time { return at }
	return e, tr
}

// verifies: REQ-AUDIT-346
//
// SendMessage takes a message whose id is 13 days behind the emitter's clock and refuses one that is a millisecond older,
// with the reason too_old. An id ahead of the clock is taken, as before.
func TestSendMessageRefusesAMessageMoreThanThirteenDaysOld(t *testing.T) {
	id, payload := builtAt(t, fixedNow)
	for _, c := range []struct {
		name  string
		clock time.Time
		old   bool
	}{
		{"at once", fixedNow, false},
		{"13 days later", fixedNow.Add(OccurredAtMaxAge), false},
		{"13 days and 1 ms later", fixedNow.Add(OccurredAtMaxAge + time.Millisecond), true},
		{"30 days later", fixedNow.Add(30 * 24 * time.Hour), true},
		{"a clock behind the id", fixedNow.Add(-24 * time.Hour), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, tr := relayAt(t, c.clock)
			err := e.SendMessage(context.Background(), id, payload)
			if !c.old {
				if err != nil || len(tr.reqs) != 1 {
					t.Fatalf("%v, %d sent", err, len(tr.reqs))
				}
				return
			}
			if err == nil {
				t.Fatal("sent")
			}
			r, _ := refusal.Reason(err)
			p, _ := refusal.FieldPath(err)
			if connect.CodeOf(err) != connect.CodeFailedPrecondition || r != "too_old" || p != "message_id.time" {
				t.Fatalf("refused with %v %s at %s", connect.CodeOf(err), r, p)
			}
			if strings.Contains(err.Error(), id) {
				t.Fatal("the error shows the id")
			}
			if len(tr.reqs) != 0 || e.Lost() != 0 {
				t.Fatalf("%d sent, %d lost", len(tr.reqs), e.Lost())
			}
		})
	}
}
