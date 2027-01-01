package emitter

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect"
)

type callerLostValue struct {
	Process string `json:"process"`
	Total   int64  `json:"total"`
	Since   int64  `json:"since"`
}

type callerLostFile struct {
	MessageID string `json:"message_id"`
	Row       struct {
		Release    string          `json:"release"`
		CallerLost callerLostValue `json:"caller_lost"`
		Record     string          `json:"record"`
	} `json:"row"`
	Cases []struct {
		Name       string          `json:"name"`
		CallerLost json.RawMessage `json:"caller_lost"`
		OK         bool            `json:"ok"`
		Path       string          `json:"path"`
		Reason     string          `json:"reason"`
	} `json:"cases"`
	Malformed []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	} `json:"malformed"`
}

func readCallerLost(t *testing.T) callerLostFile {
	t.Helper()
	var f callerLostFile
	readVectors(t, "caller-lost-vectors.json", &f)
	if len(f.Cases) == 0 || len(f.Malformed) == 0 {
		t.Fatal("no cases")
	}
	return f
}

func callerLostEvent(c callerLostValue) Event {
	ev := signEvent
	ev.CallerLost = &CallerLost{Process: c.Process, Total: c.Total, Since: c.Since}
	return ev
}

// The emitter takes a caller's count with the bounds and forms of lost, and refuses any other before anything is sent.
func TestTheCallerLostOfAnEventVectors(t *testing.T) {
	f := readCallerLost(t)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var v callerLostValue
			if err := json.Unmarshal(c.CallerLost, &v); err != nil {
				t.Fatal(err)
			}
			tr := &fakeTransport{}
			err := occurredEmitter(t, tr, nil).EmitRequired(context.Background(), callerLostEvent(v))
			if c.OK {
				if err != nil || len(tr.reqs) != 1 {
					t.Fatalf("%v, %d sent", err, len(tr.reqs))
				}
				return
			}
			wantOriginalRefusal(t, err, connect.CodeInvalidArgument, c.Reason, "caller_lost."+c.Path)
			if len(tr.reqs) != 0 {
				t.Fatal("something was sent")
			}
		})
	}
}

// verifies: REQ-AUDIT-365
//
// The record holds the count beside lost, byte for byte as in the Rust crate, and the release of the event.
func TestTheRecordCarriesTheCallerLost(t *testing.T) {
	f := readCallerLost(t)
	ev := callerLostEvent(f.Row.CallerLost)
	ev.Release, ev.MessageID = f.Row.Release, f.MessageID
	rec, _, err := occurredEmitter(t, &fakeTransport{}, nil).Record(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if string(rec) != f.Row.Record {
		t.Fatalf("record\n%s\nwant\n%s", rec, f.Row.Record)
	}
}

// A message that is built to be stored takes no count: it would be an old one when it is sent.
func TestMessageRefusesACallerLost(t *testing.T) {
	f := readCallerLost(t)
	_, _, err := occurredEmitter(t, &fakeTransport{}, nil).Message(context.Background(), callerLostEvent(f.Row.CallerLost))
	wantOriginalRefusal(t, err, connect.CodeFailedPrecondition, "call", "caller_lost")
}

// The member caller_lost of the product object is the emitter's own, as lost is: a caller cannot write it.
func TestTheProductObjectMayNotCarryCallerLost(t *testing.T) {
	ev := signEvent
	ev.ProductObject = map[string]any{"caller_lost": "x"}
	_, _, err := occurredEmitter(t, &fakeTransport{}, nil).Record(context.Background(), ev)
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "unmapped.example.caller_lost")
}

// A closed schema that names neither caller_lost nor anything of the emitter takes a record with a caller's count, alone or
// beside a member of the product's own and an original id, so that no catalogue is made again.
func TestAClosedSchemaTakesTheCallerLost(t *testing.T) {
	f := readCallerLost(t)
	tb, err := NewTable(
		[]Row{{Name: "key.sign", Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Sign"}}, Outcomes: []Status{StatusSuccess}}},
		map[string]string{DefsName: `{}`, "key.sign.schema.json": `{"type":"object","additionalProperties":false,"properties":{` +
			`"activity_id":{},"activity_name":{},"actor":{},"api":{},"category_uid":{},"class_uid":{},"metadata":{},"severity_id":{},` +
			`"src_endpoint":{},"status_id":{},"time":{},"type_uid":{},"unmapped":{"type":"object","additionalProperties":false,` +
			`"properties":{"example":{"type":"object","additionalProperties":false,"properties":{"purpose":{"type":"string"}}}}}}}`},
	)
	if err != nil {
		t.Fatal(err)
	}
	tr := &fakeTransport{}
	cfg := occurredEmitter(t, tr, nil).cfg
	cfg.Table = tb
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ev := callerLostEvent(f.Row.CallerLost)
	if err := e.EmitRequired(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	ev.ProductObject = map[string]any{"purpose": "signing"}
	ev.OriginalID = "01a160e8-5000-7000-8011-223344556677"
	if err := e.EmitRequired(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	// The schema is closed all the same.
	ev.ProductObject = map[string]any{"other": "x"}
	if err := e.EmitRequired(context.Background(), ev); err == nil {
		t.Fatal("a member the schema does not name was taken")
	}
	if len(tr.reqs) != 2 {
		t.Fatalf("%d sent", len(tr.reqs))
	}
}

// A validator takes a well-formed caller_lost against a closed schema that does not name it, and refuses any other value.
func TestAValidatorHoldsTheCallerLost(t *testing.T) {
	f := readCallerLost(t)
	s, err := ParseSchemas(map[string]string{DefsName: `{}`, "a.schema.json": `{"type":"object","additionalProperties":false,"properties":{` +
		`"metadata":{"type":"object"},"unmapped":{"type":"object","additionalProperties":false,"properties":{` +
		`"example":{"type":"object","additionalProperties":false}}}}}`})
	if err != nil {
		t.Fatal(err)
	}
	validate := func(value []byte) error {
		return s.Validate("a.schema.json", []byte(`{"metadata":{"product":{"name":"example"},"uid":"`+f.MessageID+
			`"},"unmapped":{"example":{"caller_lost":`+string(value)+`}}}`))
	}
	refusedAt := func(name string, err error) {
		t.Helper()
		var se *SchemaError
		if !errors.As(err, &se) || se.Path != "unmapped.example.caller_lost" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, c := range f.Cases {
		if err := validate(c.CallerLost); c.OK && err != nil {
			t.Errorf("%s: %v", c.Name, err)
		} else if !c.OK {
			refusedAt(c.Name, err)
		}
	}
	for _, c := range f.Malformed {
		refusedAt(c.Name, validate(c.Value))
	}
}
