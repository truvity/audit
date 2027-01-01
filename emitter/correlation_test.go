package emitter

import (
	"context"
	"encoding/json"
	"testing"

	"connectrpc.com/connect"
)

type correlationFile struct {
	MessageID string `json:"message_id"`
	Row       struct {
		Context       string `json:"context"`
		CorrelationID string `json:"correlation_id"`
		Record        string `json:"record"`
	} `json:"row"`
	Cases []struct {
		Name          string `json:"name"`
		CorrelationID string `json:"correlation_id"`
		OK            bool   `json:"ok"`
	} `json:"cases"`
}

// The id that an event names is taken when it is of the form, and refused when it is not, before anything is sent.
func TestTheCorrelationIDOfAnEventVectors(t *testing.T) {
	var f correlationFile
	readVectors(t, "correlation-id-vectors.json", &f)
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			tr := &fakeTransport{}
			ev := signEvent
			ev.CorrelationID = c.CorrelationID
			err := occurredEmitter(t, tr, nil).EmitRequired(context.Background(), ev)
			if c.OK {
				if err != nil || len(tr.reqs) != 1 {
					t.Fatalf("%v, %d sent", err, len(tr.reqs))
				}
				return
			}
			wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "correlation_id")
			if len(tr.reqs) != 0 {
				t.Fatal("something was sent")
			}
		})
	}
}

// The same cases as the id of the call, the event having none: one of the form is in the record, and any other is dropped and
// the event is sent all the same.
func TestTheCorrelationIDOfACallVectors(t *testing.T) {
	var f correlationFile
	readVectors(t, "correlation-id-vectors.json", &f)
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			tr := &fakeTransport{}
			cfg := occurredEmitter(t, tr, nil).cfg
			cfg.Correlation = func(context.Context) string { return c.CorrelationID }
			e, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.EmitRequired(context.Background(), signEvent); err != nil || len(tr.reqs) != 1 {
				t.Fatalf("%v, %d sent", err, len(tr.reqs))
			}
			var got struct {
				Metadata map[string]any `json:"metadata"`
			}
			if err := json.Unmarshal(tr.reqs[0].GetMessage().GetPayload(), &got); err != nil {
				t.Fatal(err)
			}
			v, there := got.Metadata["correlation_uid"]
			if there != c.OK || (c.OK && v != c.CorrelationID) {
				t.Fatalf("correlation_uid %v, present %v", v, there)
			}
		})
	}
}

// The id of the event wins over that of the call, byte for byte as in the Rust crate; without one the call's is taken, and a
// call's that is not of the form is dropped as before.
func TestTheEventsCorrelationIDWins(t *testing.T) {
	var f correlationFile
	readVectors(t, "correlation-id-vectors.json", &f)
	call := f.Row.Context
	cfg := occurredEmitter(t, &fakeTransport{}, nil).cfg
	cfg.Correlation = func(context.Context) string { return call }
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ev := signEvent
	ev.MessageID, ev.CorrelationID = f.MessageID, f.Row.CorrelationID
	rec, _, err := e.Record(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if string(rec) != f.Row.Record {
		t.Fatalf("record\n%s\nwant\n%s", rec, f.Row.Record)
	}
	ev.CorrelationID, call = "", "not of the form"
	rec, _, err = e.Record(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Metadata map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal(rec, &got); err != nil {
		t.Fatal(err)
	}
	if v, there := got.Metadata["correlation_uid"]; there {
		t.Fatalf("a call's id that is not of the form is in the record: %v", v)
	}
}
