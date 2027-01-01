package emitter

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

type occurredCase struct {
	Name         string `json:"name"`
	OccurredAtMS *int64 `json:"occurred_at_ms"`
	MessageID    string `json:"message_id"`
	OK           bool   `json:"ok"`
	RecordTimeMS *int64 `json:"record_time_ms"`
	Reason       string `json:"reason"`
	Path         string `json:"path"`
}

type occurredFile struct {
	NowMS      int64          `json:"now_ms"`
	MaxAgeMS   int64          `json:"max_age_ms"`
	MaxAheadMS int64          `json:"max_ahead_ms"`
	Cases      []occurredCase `json:"cases"`
	Row        struct {
		MessageID    string   `json:"message_id"`
		OccurredAtMS int64    `json:"occurred_at_ms"`
		Tenant       string   `json:"tenant"`
		Person       string   `json:"person"`
		CustomerID   string   `json:"customer_id"`
		ProductID    string   `json:"product_id"`
		Amount       int64    `json:"amount"`
		Record       string   `json:"record"`
		UsageEvents  []string `json:"usage_events"`
	} `json:"row"`
}

func readOccurred(t *testing.T) occurredFile {
	t.Helper()
	var f occurredFile
	readVectors(t, "occurred-at-vectors.json", &f)
	if len(f.Cases) == 0 || f.NowMS != fixedNow.UnixMilli() {
		t.Fatalf("%d cases at the clock %d", len(f.Cases), f.NowMS)
	}
	if f.MaxAgeMS != OccurredAtMaxAge.Milliseconds() || f.MaxAheadMS != OccurredAtMaxAhead.Milliseconds() {
		t.Fatalf("the vectors say %d and %d ms, the package %v and %v", f.MaxAgeMS, f.MaxAheadMS, OccurredAtMaxAge, OccurredAtMaxAhead)
	}
	return f
}

// occurredEmitter is the emitter of the row of the vectors, at the fixed clock.
func occurredEmitter(t *testing.T, tr *fakeTransport, keys Mac) *Emitter {
	t.Helper()
	tb, err := NewTable(
		[]Row{{Name: "key.sign", Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Sign"}}, Outcomes: []Status{StatusSuccess},
			Meters: []Meter{{Name: "example.requests", Unit: "requests", Kind: MeterCount}}}},
		map[string]string{DefsName: `{}`, "key.sign.schema.json": `{"type":"object"}`},
	)
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", Transport: tr, Pseudonyms: pseudonymsOf(keys), Table: tb,
		Correlation: func(context.Context) string { return "" }, Now: func() time.Time { return fixedNow }})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// verifies: REQ-AUDIT-330, REQ-AUDIT-331, REQ-AUDIT-332, REQ-AUDIT-333, REQ-AUDIT-334
func TestOccurredAtVectors(t *testing.T) {
	f := readOccurred(t)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			tr, keys := &fakeTransport{}, &fakeKeys{mac: testMAC()}
			e := occurredEmitter(t, tr, keys)
			ev := signEvent
			ev.MessageID = c.MessageID
			ev.Subject = &Subject{Tenant: "acme", Kind: "person", Value: "person-1"}
			if c.OccurredAtMS != nil {
				ev.OccurredAt = time.UnixMilli(*c.OccurredAtMS)
			}
			err := e.EmitRequired(context.Background(), ev)
			if !c.OK {
				if err == nil {
					t.Fatal("accepted")
				}
				r, _ := refusal.Reason(err)
				p, _ := refusal.FieldPath(err)
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || r != c.Reason || p != c.Path {
					t.Fatalf("refused with %v %s at %s, want %s at %s", connect.CodeOf(err), r, p, c.Reason, c.Path)
				}
				if c.MessageID != "" && strings.Contains(err.Error(), c.MessageID) {
					t.Fatal("the error shows the id")
				}
				if len(tr.reqs) != 0 || len(keys.reqs) != 0 {
					t.Fatal("something was sent, or the Mac was asked")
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
			v, err := ParseJSON(tr.reqs[0].GetMessage().GetPayload())
			if err != nil {
				t.Fatal(err)
			}
			if got := v.(map[string]any)["time"]; got != want {
				t.Fatalf("time = %v, want %d", got, want)
			}
		})
	}
}

// A stored row comes to the same bytes each time it is built, and its time is that of the record, of the usage events and of
// the month of the pseudonym.
//
// verifies: REQ-AUDIT-335, REQ-AUDIT-336
func TestARowBuiltLateIsTheSameEachTime(t *testing.T) {
	f := readOccurred(t)
	row := f.Row
	keys := &fakeKeys{mac: testMAC()}
	e := occurredEmitter(t, &fakeTransport{}, keys)
	ev := signEvent
	ev.Tenant, ev.MessageID, ev.OccurredAt = row.Tenant, row.MessageID, time.UnixMilli(row.OccurredAtMS)
	ev.Subject = &Subject{Tenant: row.Tenant, Kind: "person", Value: row.Person}
	ev.Usage = &Usage{CustomerID: row.CustomerID, ProductID: row.ProductID, Uses: []Use{{Meter: "example.requests", Amount: row.Amount}}}

	first, uid, err := e.Message(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	// Sub-millisecond digits are not part of the record's time, and the location is not part of the instant.
	ev.OccurredAt = time.UnixMilli(row.OccurredAtMS).Add(999 * time.Microsecond).In(time.FixedZone("x", 3600))
	again, _, err := e.Message(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, again) || uid != row.MessageID {
		t.Fatalf("the row came to\n%s\nand then\n%s", first, again)
	}
	rec, events, err := SplitPayload(first)
	if err != nil {
		t.Fatal(err)
	}
	if string(rec) != row.Record {
		t.Errorf("record\ngot  %s\nwant %s", rec, row.Record)
	}
	if len(events) != len(row.UsageEvents) {
		t.Fatalf("%d usage events, want %d", len(events), len(row.UsageEvents))
	}
	for i, ev := range events {
		if string(ev) != row.UsageEvents[i] {
			t.Errorf("usage event %d\ngot  %s\nwant %s", i, ev, row.UsageEvents[i])
		}
	}
	if got := keys.reqs[0].Epoch; got != "202610" {
		t.Errorf("the pseudonym is of the epoch %s, want the month of the action, 202610", got)
	}
}
