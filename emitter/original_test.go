package emitter

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

type originalFile struct {
	NowMS     int64  `json:"now_ms"`
	MessageID string `json:"message_id"`
	Cases     []struct {
		Name       string          `json:"name"`
		OriginalID json.RawMessage `json:"original_id"`
		OK         bool            `json:"ok"`
		Path       string          `json:"path"`
	} `json:"cases"`
	Row struct {
		OriginalID  string   `json:"original_id"`
		MessageID   string   `json:"message_id"`
		Tenant      string   `json:"tenant"`
		CustomerID  string   `json:"customer_id"`
		ProductID   string   `json:"product_id"`
		Amount      int64    `json:"amount"`
		Record      string   `json:"record"`
		UsageEvents []string `json:"usage_events"`
	} `json:"row"`
}

func readOriginal(t *testing.T) originalFile {
	t.Helper()
	var f originalFile
	readVectors(t, "original-id-vectors.json", &f)
	if len(f.Cases) == 0 || f.NowMS != fixedNow.UnixMilli() {
		t.Fatalf("%d cases at the clock %d", len(f.Cases), f.NowMS)
	}
	return f
}

// originalEvent is the event of the row of the vectors, with the original id.
func originalEvent(f originalFile, original string) Event {
	ev := signEvent
	ev.Tenant, ev.MessageID, ev.OriginalID = f.Row.Tenant, f.Row.MessageID, original
	ev.Subject = &Subject{Tenant: "acme", Kind: "person", Value: "person-1"}
	ev.Usage = &Usage{CustomerID: f.Row.CustomerID, ProductID: f.Row.ProductID, Uses: []Use{{Meter: "example.requests", Amount: f.Row.Amount}}}
	return ev
}

func wantOriginalRefusal(t *testing.T, err error, code connect.Code, reason, path string) {
	t.Helper()
	if err == nil {
		t.Fatal("accepted")
	}
	r, _ := refusal.Reason(err)
	p, _ := refusal.FieldPath(err)
	if connect.CodeOf(err) != code || r != reason || p != path {
		t.Fatalf("refused with %v %s at %s, want %v %s at %s", connect.CodeOf(err), r, p, code, reason, path)
	}
}

// verifies: REQ-AUDIT-349
//
// The emitter takes an original id that is a canonical UUIDv7 older than the message id, and refuses any other before the Mac
// is asked and anything is sent. The error holds no value.
func TestTheOriginalIDOfAnEventVectors(t *testing.T) {
	f := readOriginal(t)
	for _, c := range f.Cases {
		var original string
		if json.Unmarshal(c.OriginalID, &original) != nil || original == "" {
			continue // an event cannot say it
		}
		t.Run(c.Name, func(t *testing.T) {
			tr, keys := &fakeTransport{}, &fakeKeys{mac: testMAC()}
			e := occurredEmitter(t, tr, keys)
			err := e.EmitRequired(context.Background(), originalEvent(f, original))
			if c.OK {
				if err != nil || len(tr.reqs) != 1 {
					t.Fatalf("%v, %d sent", err, len(tr.reqs))
				}
				return
			}
			wantOriginalRefusal(t, err, connect.CodeFailedPrecondition, "original_id", c.Path)
			if strings.Contains(err.Error(), original) {
				t.Fatal("the error shows the value")
			}
			if len(tr.reqs) != 0 || len(keys.reqs) != 0 {
				t.Fatal("something was sent, or the Mac was asked")
			}
		})
	}
}

// verifies: REQ-AUDIT-349
//
// The record and each usage event of a repair carry the original id, byte for byte as in the Rust crate, and the message is
// sent again as it is by SendMessage.
func TestTheRecordAndTheUsageEventsCarryTheOriginalID(t *testing.T) {
	f := readOriginal(t)
	tr := &fakeTransport{}
	e := occurredEmitter(t, tr, &fakeKeys{mac: testMAC()})
	payload, id, err := e.Message(context.Background(), originalEvent(f, f.Row.OriginalID))
	if err != nil {
		t.Fatal(err)
	}
	rec, events, err := SplitPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range events {
		got = append(got, string(ev))
	}
	if string(rec) != f.Row.Record || !slices.Equal(got, f.Row.UsageEvents) {
		t.Fatalf("record %s\nevents %q", rec, got)
	}
	if err := e.SendMessage(context.Background(), id, payload); err != nil {
		t.Fatal(err)
	}
}

// verifies: REQ-AUDIT-349
//
// An event with no usage part, and one whose id the emitter makes, may carry an original id too.
func TestAnEventWithoutUsageOrIDCarriesTheOriginalID(t *testing.T) {
	f := readOriginal(t)
	e := occurredEmitter(t, &fakeTransport{}, &fakeKeys{mac: testMAC()})
	ev := signEvent
	ev.OriginalID = f.Row.OriginalID
	rec, _, err := e.Record(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rec), `"unmapped":{"example":{"original_id":"`+f.Row.OriginalID+`"}}`) {
		t.Fatalf("%s", rec)
	}
}

// verifies: REQ-AUDIT-349
//
// The member original_id of the product object is the emitter's own, as lost is: a caller cannot write it.
func TestTheProductObjectMayNotCarryOriginalID(t *testing.T) {
	e := occurredEmitter(t, &fakeTransport{}, &fakeKeys{mac: testMAC()})
	ev := signEvent
	ev.ProductObject = map[string]any{"original_id": "01a1660e-ac7b-7000-8011-223344556677"}
	_, _, err := e.Record(context.Background(), ev)
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "unmapped.example.original_id")
}

// verifies: REQ-AUDIT-350
//
// A validator takes a record that carries a well-formed original_id against a closed schema that does not name the member,
// so that a catalogue made before record 0050 still serves, and refuses a malformed one at its path.
func TestAValidatorTakesAWellFormedOriginalIDVectors(t *testing.T) {
	f := readOriginal(t)
	s, err := ParseSchemas(map[string]string{DefsName: `{}`, "a.schema.json": `{"type":"object","additionalProperties":false,"properties":{` +
		`"metadata":{"type":"object"},"unmapped":{"type":"object","additionalProperties":false,"properties":{` +
		`"example":{"type":"object","additionalProperties":false}}}}}`})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			rec := `{"metadata":{"product":{"name":"example"},"uid":"` + f.MessageID + `"},"unmapped":{"example":{"original_id":` + string(c.OriginalID) + `}}}`
			err := s.Validate("a.schema.json", []byte(rec))
			if c.OK {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var se *SchemaError
			if !errors.As(err, &se) || se.Path != "unmapped.example.original_id" {
				t.Fatalf("%v", err)
			}
		})
	}
}
