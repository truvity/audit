package writerd

import (
	"context"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// A record that the relay of a product built 12 days after its action is accepted with its usage: the writer holds the id to
// the record's time, and both to its window of 14 days (record 0046).
//
// verifies: REQ-AUDIT-338
func TestARecordBuiltTwelveDaysAfterItsActionIsAccepted(t *testing.T) {
	clk := &testClock{t: windowStart}
	e := newEnv(t)
	e.metered()
	e.cfg.Now = clk.now
	e.cfg.Mono = clk.mono
	em, err := audit.New(audit.Config{Product: testProject, Component: "key", Scope: testScope, Release: "0.0.0-dev",
		Transport: dummyTransport{}, Table: meteredTable(t), Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	at := windowStart.Add(-12 * day)
	id := uuidV7At(t, at)
	payload, uid, err := em.Message(context.Background(), audit.Event{
		Action: audit.Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"},
		Status: audit.StatusSuccess, Tenant: "acme", Caller: "signer", Operation: "Sign",
		MessageID: id, OccurredAt: at,
		Usage: &audit.Usage{CustomerID: "cust-1", ProductID: "prod-1", Uses: twoUses()},
	})
	if err != nil {
		t.Fatal(err)
	}
	process(t, e.direct(t), message{uid, payload})

	es := logEntries(t, e.logDir())
	if got := recordUIDs(es); len(got) != 1 || got[0] != id {
		t.Fatalf("records = %v, want %s", got, id)
	}
	if seals := sealEntries(es); seals[0]["refused"] != float64(0) {
		t.Fatalf("the seal entry = %v, want no refusal", seals[0])
	}
	if got := recordEntries(es)[0]["time"]; got != float64(at.UnixMilli()) {
		t.Fatalf("time = %v, want the time of the action %d", got, at.UnixMilli())
	}
	if got := usageEntries(t, e); len(got) == 0 {
		t.Fatal("no usage was stored")
	}
	e.mustVerify(t)
}
