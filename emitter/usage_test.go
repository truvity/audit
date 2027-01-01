package emitter

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

type meterJSON struct {
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Kind     string `json:"kind"`
	Combine  string `json:"combine"`
	Outcomes []int  `json:"outcomes"`
	Retired  bool   `json:"retired"`
}

func (m meterJSON) meter() Meter {
	var outs []Status
	for _, o := range m.Outcomes {
		outs = append(outs, Status(o))
	}
	return Meter{Name: m.Name, Unit: m.Unit, Kind: MeterKind(m.Kind), Combine: m.Combine, Outcomes: outs, Retired: m.Retired}
}

type usageJSON struct {
	CustomerID     string  `json:"customer_id"`
	ProductID      string  `json:"product_id"`
	OrganizationID *string `json:"organization_id"`
	RequestID      string  `json:"request_id"`
	Key            string  `json:"key"`
	Uses           []struct {
		Meter  string `json:"meter"`
		Amount int64  `json:"amount"`
	} `json:"uses"`
}

func (u usageJSON) usage() Usage {
	out := Usage{CustomerID: u.CustomerID, ProductID: u.ProductID, OrganizationID: u.OrganizationID, RequestID: u.RequestID, Key: u.Key}
	for _, x := range u.Uses {
		out.Uses = append(out.Uses, Use{Meter: x.Meter, Amount: x.Amount})
	}
	return out
}

type usageFile struct {
	MaxEvents int         `json:"max_events"`
	Meters    []meterJSON `json:"meters"`
	Cases     []struct {
		Name      string    `json:"name"`
		Component string    `json:"component"`
		UID       string    `json:"uid"`
		TimeMS    int64     `json:"time_ms"`
		Tenant    string    `json:"tenant"`
		Status    int       `json:"status"`
		Usage     usageJSON `json:"usage"`
		Expected  []string  `json:"expected"`
	} `json:"cases"`
	Refusals []struct {
		Name   string    `json:"name"`
		Status int       `json:"status"`
		Usage  usageJSON `json:"usage"`
		Reason string    `json:"reason"`
		Path   string    `json:"path"`
	} `json:"refusals"`
	Envelopes []struct {
		Name       string   `json:"name"`
		Record     string   `json:"record"`
		Events     []string `json:"events"`
		PayloadHex string   `json:"payload_hex"`
		SHA384     string   `json:"sha384"`
	} `json:"envelopes"`
	EnvelopeRefusals []struct {
		Name       string `json:"name"`
		PayloadHex string `json:"payload_hex"`
		Path       string `json:"path"`
	} `json:"envelope_refusals"`
}

func readUsageVectors(t *testing.T) (usageFile, []Meter) {
	t.Helper()
	var f usageFile
	readVectors(t, "usage-vectors.json", &f)
	if len(f.Cases) == 0 || len(f.Refusals) == 0 || len(f.Envelopes) == 0 || len(f.EnvelopeRefusals) == 0 {
		t.Fatal("the usage vector file is empty")
	}
	if f.MaxEvents != MaxUsageEvents {
		t.Fatalf("max_events %d, MaxUsageEvents %d", f.MaxEvents, MaxUsageEvents)
	}
	meters := make([]Meter, 0, len(f.Meters))
	for _, m := range f.Meters {
		meters = append(meters, m.meter())
	}
	return f, meters
}

func wantRefusal(t *testing.T, err error, reason, path string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted; want %s at %s", reason, path)
	}
	r, _ := refusal.Reason(err)
	p, _ := refusal.FieldPath(err)
	if r != reason || p != path {
		t.Fatalf("refused with %s at %s; want %s at %s (%v)", r, p, reason, path, err)
	}
}

// verifies: REQ-AUDIT-095, REQ-AUDIT-110, REQ-AUDIT-190
func TestUsageVectors(t *testing.T) {
	f, meters := readUsageVectors(t)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := BuildUsage(UsageInput{
				Component: c.Component, UID: c.UID, TimeMS: c.TimeMS, Tenant: c.Tenant, Status: Status(c.Status), Meters: meters,
				Usage: c.Usage.usage(),
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.Expected) {
				t.Fatalf("%d events, want %d", len(got), len(c.Expected))
			}
			for i := range got {
				if string(got[i]) != c.Expected[i] {
					t.Errorf("event %d:\n got %s\nwant %s", i, got[i], c.Expected[i])
				}
			}
		})
	}
}

// verifies: REQ-AUDIT-132, REQ-AUDIT-193, REQ-AUDIT-194, REQ-AUDIT-195
func TestUsageRefusalVectors(t *testing.T) {
	f, meters := readUsageVectors(t)
	for _, c := range f.Refusals {
		t.Run(c.Name, func(t *testing.T) {
			_, err := BuildUsage(UsageInput{
				Component: "billing", UID: "01950000-0000-7000-8000-000000000001", TimeMS: 1, Tenant: "acme", Status: Status(c.Status),
				Meters: meters, Usage: c.Usage.usage(),
			})
			wantRefusal(t, err, c.Reason, c.Path)
		})
	}
}

func TestEnvelopeVectors(t *testing.T) {
	f, _ := readUsageVectors(t)
	for _, c := range f.Envelopes {
		t.Run(c.Name, func(t *testing.T) {
			events := make([][]byte, 0, len(c.Events))
			for _, e := range c.Events {
				events = append(events, []byte(e))
			}
			got, err := EncodePayload([]byte(c.Record), events)
			if err != nil {
				t.Fatal(err)
			}
			if hex.EncodeToString(got) != c.PayloadHex {
				t.Fatalf("payload\n got %x\nwant %s", got, c.PayloadHex)
			}
			sum := sha512.Sum384(got)
			if hex.EncodeToString(sum[:]) != c.SHA384 {
				t.Errorf("sha384 %x, want %s", sum, c.SHA384)
			}
			rec, evs, err := SplitPayload(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(rec) != c.Record || len(evs) != len(events) {
				t.Fatalf("split: %d events", len(evs))
			}
			for i := range evs {
				if !bytes.Equal(evs[i], events[i]) {
					t.Errorf("split: event %d differs", i)
				}
			}
		})
	}
	for _, c := range f.EnvelopeRefusals {
		t.Run(c.Name, func(t *testing.T) {
			p, err := hex.DecodeString(c.PayloadHex)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = SplitPayload(p)
			wantRefusal(t, err, "envelope", c.Path)
		})
	}
}

// meteredTable is openTable's action with the meters of the usage vectors.
func meteredTable(t *testing.T) *Table {
	t.Helper()
	_, meters := readUsageVectors(t)
	tb, err := NewTable(
		[]Row{{Name: "key.sign", Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Sign"}}, Outcomes: []Status{StatusSuccess, StatusFailure}, Meters: meters}},
		map[string]string{DefsName: `{}`, "key.sign.schema.json": `{"type":"object"}`},
	)
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func meteredEmitter(t *testing.T, tr *fakeTransport) *Emitter {
	t.Helper()
	e := newTestEmitter(t, tr, nil)
	e.table = meteredTable(t)
	return e
}

func org(s string) *string { return &s }

func meteredEvent(status Status, uses ...Use) Event {
	ev := signEvent
	ev.Status, ev.Tenant = status, "acme"
	if status == StatusFailure {
		ev.StatusCode = "refused"
	}
	ev.Usage = &Usage{CustomerID: "cust-42", ProductID: "example", OrganizationID: org("org-7"), Uses: uses}
	return ev
}

// verifies: REQ-AUDIT-108, REQ-AUDIT-110, REQ-AUDIT-189
func TestOneCallBuildsTheRecordAndItsUsageEventsUnderOneMessageID(t *testing.T) {
	tr := &fakeTransport{}
	e := meteredEmitter(t, tr)
	ev := meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 2}, Use{Meter: "example.stored", Amount: 10})
	if err := e.EmitRequired(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(tr.reqs) != 1 {
		t.Fatalf("%d messages, want 1", len(tr.reqs))
	}
	m := tr.reqs[0]
	if !m.GetBlocking() {
		t.Error("a message with usage was not sent blocking: it must wait until the transport holds it durably")
	}
	payload := m.GetMessage().GetPayload()
	if payload[0] != EnvelopeVersion {
		t.Fatalf("the payload begins with %#x, want the envelope", payload[0])
	}
	rec, events, err := SplitPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
		Time int64 `json:"time"`
	}
	if err := json.Unmarshal(rec, &r); err != nil {
		t.Fatal(err)
	}
	if r.Metadata.UID != m.GetMessage().GetId() {
		t.Fatalf("record uid %q, message id %q", r.Metadata.UID, m.GetMessage().GetId())
	}
	if len(events) != 2 {
		t.Fatalf("%d events, want 2", len(events))
	}
	for i, raw := range events {
		var u struct {
			ID, Source, Type, Subject, Time string
			Data                            map[string]any
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.Fatal(err)
		}
		if want := r.Metadata.UID + "/" + string(rune('0'+i)); u.ID != want {
			t.Errorf("event %d id %q, want %q", i, u.ID, want)
		}
		if u.Source != "key" || u.Subject != "acme" || u.Time != "2026-11-04T00:00:00.000Z" {
			t.Errorf("event %d: source %q subject %q time %q", i, u.Source, u.Subject, u.Time)
		}
		if u.Data["customer_id"] != "cust-42" || u.Data["product_id"] != "example" || u.Data["organization_id"] != "org-7" {
			t.Errorf("event %d data %v", i, u.Data)
		}
	}
	// The same event through EmitBlocking: blocking, the envelope, a new message id.
	if err := e.EmitBlocking(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if !tr.reqs[1].GetBlocking() || tr.reqs[1].GetMessage().GetPayload()[0] != EnvelopeVersion {
		t.Error("EmitBlocking did not send the envelope blocking")
	}
}

func TestAMessageWithoutUsageEventsIsTheBareRecord(t *testing.T) {
	tr := &fakeTransport{}
	e := meteredEmitter(t, tr)
	plain := signEvent
	if err := e.EmitRequired(context.Background(), plain); err != nil {
		t.Fatal(err)
	}
	// A failure that no listed meter records: the record is written, and carries no usage (record 0007).
	if err := e.EmitRequired(context.Background(), meteredEvent(StatusFailure, Use{Meter: "example.requests", Amount: 1})); err != nil {
		t.Fatal(err)
	}
	for i, r := range tr.reqs {
		if p := r.GetMessage().GetPayload(); p[0] != '{' {
			t.Errorf("message %d is not a bare record", i)
		}
		if r.GetBlocking() {
			t.Errorf("message %d without usage events was sent blocking by EmitRequired", i)
		}
	}
	rec, _, err := e.Record(context.Background(), plain)
	if err != nil {
		t.Fatal(err)
	}
	msg, _, err := e.Message(context.Background(), plain)
	if err != nil {
		t.Fatal(err)
	}
	// The uids differ, so compare the layout: Message of an event without usage is Record's bytes.
	if len(rec) != len(msg) || rec[0] != '{' || msg[0] != '{' {
		t.Error("Message of an event without usage is not the bare record")
	}
}

// verifies: REQ-AUDIT-189
func TestABestEffortCallThatCarriesUsageIsRefusedNotDowngraded(t *testing.T) {
	tr := &fakeTransport{}
	e := meteredEmitter(t, tr)
	ev := meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 1})
	for name, call := range map[string]func(context.Context, Event) error{
		"Emit": e.Emit, "EmitBlockingBestEffort": e.EmitBlockingBestEffort,
	} {
		wantRefusal(t, call(context.Background(), ev), "call", "usage")
		var ce *connect.Error
		if err := call(context.Background(), ev); !errors.As(err, &ce) || ce.Code() != connect.CodeFailedPrecondition {
			t.Errorf("%s: %v, want failed_precondition", name, err)
		}
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages sent; a best-effort call with usage sends nothing", len(tr.reqs))
	}
	if e.Lost() != 0 {
		t.Fatalf("lost %d: a usage record is never counted as lost", e.Lost())
	}
}

// verifies: REQ-AUDIT-189
func TestAnOperationWhoseUsageTheTransportDoesNotAcceptFailsAndCountsNoLoss(t *testing.T) {
	tr := &fakeTransport{err: connect.NewError(connect.CodeUnavailable, errors.New("spool full"))}
	e := meteredEmitter(t, tr)
	err := e.EmitRequired(context.Background(), meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 1}))
	if err == nil {
		t.Fatal("the emit succeeded although the transport refused the message")
	}
	if e.Lost() != 0 {
		t.Fatalf("lost %d, want 0", e.Lost())
	}
	// A best-effort security fact under the same failure is lost and counted (record 0005), unlike the usage record.
	if err := e.Emit(context.Background(), signEvent); err == nil {
		t.Fatal("the best-effort emit succeeded")
	}
	if e.Lost() != 1 {
		t.Fatalf("lost %d, want 1", e.Lost())
	}
}

func TestAnUndeclaredMeterIsRefusedBeforeAnythingIsSent(t *testing.T) {
	tr := &fakeTransport{}
	e := meteredEmitter(t, tr)
	wantRefusal(t, e.EmitRequired(context.Background(), meteredEvent(StatusSuccess, Use{Meter: "example.unknown", Amount: 1})), "meter", "usage.uses[0].meter")
	// An action whose row declares no meter carries none.
	plainEmitter := newTestEmitter(t, tr, nil)
	wantRefusal(t, plainEmitter.EmitRequired(context.Background(), meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 1})), "meter", "usage.uses[0].meter")
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages sent", len(tr.reqs))
	}
}

func TestTheTableRefusesAMeterNoDocumentCouldDeclare(t *testing.T) {
	row := func(ms ...Meter) Row {
		return Row{Name: "key.sign", Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Sign"}}, Outcomes: []Status{StatusSuccess}, Meters: ms}
	}
	docs := map[string]string{DefsName: `{}`, "key.sign.schema.json": `{"type":"object"}`, "key.read.schema.json": `{"type":"object"}`}
	count := Meter{Name: "example.requests", Unit: "requests", Kind: MeterCount}
	for name, rows := range map[string][]Row{
		"a name that is not a word":  {row(Meter{Name: "Example Requests", Unit: "requests", Kind: MeterCount})},
		"a unit that is not a word":  {row(Meter{Name: "example.requests", Unit: "Requests", Kind: MeterCount})},
		"an unknown kind":            {row(Meter{Name: "example.requests", Unit: "requests", Kind: "sum"})},
		"a gauge without combining":  {row(Meter{Name: "example.stored", Unit: "bytes", Kind: MeterGauge})},
		"a count with a combination": {row(Meter{Name: "example.requests", Unit: "requests", Kind: MeterCount, Combine: "max"})},
		"an unknown outcome":         {row(Meter{Name: "example.requests", Unit: "requests", Kind: MeterCount, Outcomes: []Status{3}})},
		"an outcome twice":           {row(Meter{Name: "example.requests", Unit: "requests", Kind: MeterCount, Outcomes: []Status{1, 1}})},
		"a meter twice in a row":     {row(count, count)},
		"two declarations differ": {row(count), func() Row {
			r := row(Meter{Name: "example.requests", Unit: "bytes", Kind: MeterCount})
			r.Name = "key.read"
			return r
		}()},
	} {
		if _, err := NewTable(rows, docs); err == nil || !strings.Contains(err.Error(), "meter") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// One meter named alike by two rows is one declaration.
	r2 := row(count)
	r2.Name = "key.read"
	if _, err := NewTable([]Row{row(count), r2}, docs); err != nil {
		t.Fatal(err)
	}
}

// verifies: REQ-AUDIT-272
func TestACallerSuppliedMessageIDIsTheRecordsAndTheEventsPrefix(t *testing.T) {
	tr := &fakeTransport{}
	e := meteredEmitter(t, tr)
	id := NewUUIDv7(fixedNow)
	ev := meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 2}, Use{Meter: "example.stored", Amount: 10})
	ev.MessageID = id
	// The same operation, tried twice: the product passes the id of the first attempt.
	for range 2 {
		if err := e.EmitRequired(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(tr.reqs) != 2 {
		t.Fatalf("%d messages, want 2", len(tr.reqs))
	}
	for i, r := range tr.reqs {
		if got := r.GetMessage().GetId(); got != id {
			t.Fatalf("message %d has id %q, want the caller's %q", i, got, id)
		}
		rec, events, err := SplitPayload(r.GetMessage().GetPayload())
		if err != nil {
			t.Fatal(err)
		}
		var rr struct {
			Metadata struct {
				UID string `json:"uid"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(rec, &rr); err != nil {
			t.Fatal(err)
		}
		if rr.Metadata.UID != id {
			t.Errorf("message %d: metadata.uid %q, want %q", i, rr.Metadata.UID, id)
		}
		for n, raw := range events {
			var u struct{ ID string }
			if err := json.Unmarshal(raw, &u); err != nil {
				t.Fatal(err)
			}
			if want := id + "/" + string(rune('0'+n)); u.ID != want {
				t.Errorf("message %d event %d: id %q, want %q", i, n, u.ID, want)
			}
		}
	}
	// Both attempts built the same bytes at the same clock: the writer's dedup by message id stores them once.
	if !bytes.Equal(tr.reqs[0].GetMessage().GetPayload(), tr.reqs[1].GetMessage().GetPayload()) {
		t.Error("two attempts under one id and one clock built different payloads")
	}
	// Message and Record take the same id.
	_, mid, err := e.Message(context.Background(), ev)
	if err != nil || mid != id {
		t.Fatalf("Message id %q, %v; want %q", mid, err, id)
	}
	_, rid, err := e.Record(context.Background(), ev)
	if err != nil || rid != id {
		t.Fatalf("Record id %q, %v; want %q", rid, err, id)
	}
	// Without an id the emitter still makes a fresh one for each call.
	ev.MessageID = ""
	if err := e.EmitRequired(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if err := e.EmitRequired(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	a, b := tr.reqs[2].GetMessage().GetId(), tr.reqs[3].GetMessage().GetId()
	if a == b || a == id || b == id {
		t.Errorf("default ids %q and %q should differ from each other and from %q", a, b, id)
	}
}

// verifies: REQ-AUDIT-272
func TestAMessageIDThatIsNotAUUIDv7OrIsFarFromTheClockIsRefusedBeforeAnythingIsSent(t *testing.T) {
	tr := &fakeTransport{}
	keys := &fakeKeys{mac: testMAC()}
	e := meteredEmitter(t, tr)
	e.cfg.Pseudonyms = pseudonymsOf(keys)
	for _, c := range []struct{ id, path string }{
		{"order-1234", "message_id"},
		{"01a1a3da-fc00-4000-8011-223344556677", "message_id"}, // version 4
		{NewUUIDv7(fixedNow.Add(-time.Hour)), "message_id.time"},
		{NewUUIDv7(fixedNow.Add(time.Hour)), "message_id.time"},
	} {
		ev := meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 1})
		ev.Subject = &Subject{Tenant: "acme", Kind: "person", Value: "u-1"}
		ev.MessageID = c.id
		err := e.EmitRequired(context.Background(), ev)
		wantRefusal(t, err, "message_id", c.path)
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%q: code %v, want failed_precondition", c.id, connect.CodeOf(err))
		}
		if strings.Contains(err.Error(), c.id) {
			t.Errorf("the error shows the id %q", c.id)
		}
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages sent", len(tr.reqs))
	}
	if len(keys.reqs) != 0 {
		t.Fatalf("%d Mac calls: the id is checked before the seal host is asked", len(keys.reqs))
	}
	// A refused usage call is the operation's failure, not a lost fact.
	if e.Lost() != 0 {
		t.Fatalf("lost %d, want 0", e.Lost())
	}
	// A best-effort call with a bad id is a lost fact, like any other refusal of an event.
	ev := signEvent
	ev.MessageID = "order-1234"
	wantRefusal(t, e.Emit(context.Background(), ev), "message_id", "message_id")
	if e.Lost() != 1 {
		t.Fatalf("lost %d, want 1", e.Lost())
	}
}

// verifies: REQ-AUDIT-272
func TestAMessagePrebuiltAnHourEarlierIsSentUnchangedUnderItsOwnID(t *testing.T) {
	ctx := context.Background()
	// The product builds the whole message at action time, and stores the bytes with its action.
	builder := meteredEmitter(t, &fakeTransport{})
	at := fixedNow.Add(-time.Hour)
	builder.now = func() time.Time { return at }
	id := NewUUIDv7(at)
	ev := meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 2})
	ev.MessageID = id
	payload, mid, err := builder.Message(ctx, ev)
	if err != nil || mid != id {
		t.Fatalf("Message id %q, %v; want %q", mid, err, id)
	}
	stored := bytes.Clone(payload)

	// An hour later the relay sends the stored bytes through an emitter whose clock has moved on.
	tr := &fakeTransport{}
	relay := meteredEmitter(t, tr)
	// Building and sending at once is checked against the clock: the same id is an hour away from it.
	wantRefusal(t, relay.EmitRequired(ctx, ev), "message_id", "message_id.time")
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages sent by a refused build", len(tr.reqs))
	}
	// Sending the prebuilt bytes is not.
	for range 2 {
		if err := relay.SendMessage(ctx, id, stored); err != nil {
			t.Fatalf("SendMessage of a message built an hour earlier: %v", err)
		}
	}
	if len(tr.reqs) != 2 {
		t.Fatalf("%d messages, want 2", len(tr.reqs))
	}
	for i, r := range tr.reqs {
		if got := r.GetMessage().GetId(); got != id {
			t.Errorf("send %d: id %q, want %q", i, got, id)
		}
		if !bytes.Equal(r.GetMessage().GetPayload(), stored) {
			t.Errorf("send %d: the payload changed", i)
		}
		if !r.GetBlocking() {
			t.Errorf("send %d: not blocking", i)
		}
	}
	// A repeat is the same id and the same bytes: the writer's dedup by id stores it once (writerd's
	// TestAMessageBuiltHoursEarlierIsSealedLateOnceAndStaleOnlyPastTheWindow).
	if relay.Lost() != 0 {
		t.Fatalf("lost %d, want 0", relay.Lost())
	}
	// A failure of the transport is the relay's to retry, and is not counted either.
	tr.err = errors.New("down")
	if err := relay.SendMessage(ctx, id, stored); err == nil {
		t.Fatal("a transport failure was swallowed")
	}
	if relay.Lost() != 0 {
		t.Fatalf("lost %d after a failed send, want 0", relay.Lost())
	}
}

// verifies: REQ-AUDIT-272
func TestSendMessageRefusesAFrameThatTheWriterWouldNotTake(t *testing.T) {
	ctx := context.Background()
	tr := &fakeTransport{}
	e := meteredEmitter(t, tr)
	id := NewUUIDv7(fixedNow)
	ev := meteredEvent(StatusSuccess, Use{Meter: "example.requests", Amount: 1})
	ev.MessageID = id
	good, _, err := e.Message(ctx, ev)
	if err != nil {
		t.Fatal(err)
	}
	// A record whose id is an hour from its time: BuildRecord is the pure serialiser, so it makes what no emitter would.
	far := NewUUIDv7(fixedNow.Add(-time.Hour))
	skewed, err := BuildRecord(RecordInput{
		Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", UID: far, TimeMS: fixedNow.UnixMilli(), Event: ev,
	})
	if err != nil {
		t.Fatal(err)
	}
	other := NewUUIDv7(fixedNow)
	for _, c := range []struct {
		name, id string
		payload  []byte
		reason   string
		path     string
	}{
		{"an id that is not a UUIDv7", "order-1234", good, "message_id", "message_id"},
		{"an id that is not the record's", other, good, "message_id", "metadata.uid"},
		{"an id far from the record's time", far, skewed, "message_id", "message_id.time"},
		{"a payload that is no envelope", id, []byte("garbage"), "envelope", "version"},
		{"a record that is not the schema's", id, []byte(`{"metadata":{"uid":"` + id + `"}}`), "schema", "metadata.event_code"},
	} {
		err := e.SendMessage(ctx, c.id, c.payload)
		wantRefusal(t, err, c.reason, c.path)
		if strings.Contains(err.Error(), c.id) {
			t.Errorf("%s: the error shows the id", c.name)
		}
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages sent", len(tr.reqs))
	}
	// And the good message goes.
	if err := e.SendMessage(ctx, id, good); err != nil || len(tr.reqs) != 1 {
		t.Fatalf("%v, %d sent", err, len(tr.reqs))
	}
}

// The names of a usage event have one form in both emitters, the writer and the configuration loader (vectors/usage-names.json).
//
// verifies: REQ-AUDIT-297
func TestUsageNames(t *testing.T) {
	type values struct{ Accept, Refuse []string }
	var f struct {
		Meter      values `json:"meter"`
		Unit       values `json:"unit"`
		ProductID  values `json:"product_id"`
		CustomerID values `json:"customer_id"`
	}
	readVectors(t, "usage-names.json", &f)
	usage := func(customer, product, organisation string) error {
		return validateUsage(&Usage{CustomerID: customer, ProductID: product, OrganizationID: &organisation, Uses: []Use{{Meter: "a", Amount: 1}}}, []Meter{{Name: "a"}})
	}
	// valid is the function a product calls; check is the emitter's own refusal. Both give the answer of the file.
	for name, c := range map[string]struct {
		values
		valid func(v string) bool
		check func(v string) error
	}{
		"meter": {f.Meter, ValidMeter, func(v string) error {
			return checkMeters("a.b", []Meter{{Name: v, Unit: "requests", Kind: MeterCount}})
		}},
		"unit": {f.Unit, ValidUnit, func(v string) error {
			return checkMeters("a.b", []Meter{{Name: "a", Unit: v, Kind: MeterCount}})
		}},
		"product_id":      {f.ProductID, ValidProductID, func(v string) error { return usage("c", v, "o") }},
		"customer_id":     {f.CustomerID, ValidCustomerID, func(v string) error { return usage(v, "p", "o") }},
		"organization_id": {f.CustomerID, ValidCustomerID, func(v string) error { return usage("c", "p", v) }},
	} {
		if len(c.Accept) == 0 || len(c.Refuse) == 0 {
			t.Fatalf("%s: no values", name)
		}
		for want, list := range map[bool][]string{true: c.Accept, false: c.Refuse} {
			for _, v := range list {
				if got := c.valid(v); got != want {
					t.Errorf("%s %q: the exported check says %t, want %t", name, v, got, want)
				}
				if err := c.check(v); (err == nil) != want {
					t.Errorf("%s %q: the emitter's refusal is %v, want accepted %t", name, v, err, want)
				}
			}
		}
	}
}
