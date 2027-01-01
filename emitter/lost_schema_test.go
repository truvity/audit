package emitter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

type lostCase struct {
	Name string          `json:"name"`
	Lost json.RawMessage `json:"lost"`
	OK   bool            `json:"ok"`
	At   string          `json:"at"`
}

// The cases of lost that the Go emitter, the Rust crate and the writer pass.
func readLostCases(t *testing.T) []lostCase {
	t.Helper()
	b, err := os.ReadFile("vectors/lost-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []lostCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	return f.Cases
}

// lostSchema is a closed document of an action whose product object is the one given.
func lostSchema(object string) string {
	return `{"type":"object","additionalProperties":false,"properties":{` +
		`"activity_id":{},"activity_name":{},"actor":{},"api":{},"category_uid":{},"class_uid":{},"metadata":{},"severity_id":{},` +
		`"src_endpoint":{},"status_id":{},"time":{},"type_uid":{},"unmapped":{"type":"object","additionalProperties":false,` +
		`"properties":{"example":` + object + `}}}}`
}

// verifies: REQ-AUDIT-399
//
// A closed product object that does not name lost takes the records that follow a lost fact: they carry lost.
func TestAClosedSchemaTakesTheLost(t *testing.T) {
	tb, err := NewTable(
		[]Row{{Name: "key.sign", Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Sign"}}, Outcomes: []Status{StatusSuccess}}},
		map[string]string{DefsName: `{}`, "key.sign.schema.json": lostSchema(`{"type":"object","additionalProperties":false,"properties":{"purpose":{"type":"string"}}}`)},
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
	ev := signEvent
	ev.Tenant = "t-1"
	tr.fail(errFull)
	if err := e.Emit(context.Background(), ev); err == nil {
		t.Fatal("the fact was not lost")
	}
	tr.fail(nil)
	sent := len(tr.reqs)
	ev.ProductObject = map[string]any{"purpose": "signing"}
	if err := e.Emit(context.Background(), ev); err != nil {
		t.Fatalf("the next record: %v", err)
	}
	if n, ok := lostOf(t, tr.reqs[sent]); !ok || n.total != 1 {
		t.Fatalf("the next record carries %+v", n)
	}
	ev.ProductObject = nil
	if err := e.Emit(context.Background(), ev); err != nil {
		t.Fatalf("the one after it: %v", err)
	}
}

// verifies: REQ-AUDIT-399
//
// A validator takes a well-formed lost against a closed schema that does not name it and refuses any other value at the
// member. A schema that declares lost keeps what it accepted, also one that requires it.
func TestAValidatorHoldsTheLost(t *testing.T) {
	documents := map[string]string{
		"not named": `{"type":"object","additionalProperties":false}`,
		"declared":  `{"type":"object","additionalProperties":false,"properties":{"lost":{"type":"object"}}}`,
		"required":  `{"type":"object","additionalProperties":false,"required":["lost"],"properties":{"lost":{"type":"object"}}}`,
	}
	for document, object := range documents {
		s, err := ParseSchemas(map[string]string{DefsName: `{}`, "a.schema.json": lostSchema(object)})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range readLostCases(t) {
			err := s.Validate("a.schema.json", []byte(`{"metadata":{"product":{"name":"example"}},"unmapped":{"example":{"lost":`+string(c.Lost)+`}}}`))
			var se *SchemaError
			switch {
			case c.OK && err != nil:
				t.Errorf("%s, %s: %v", document, c.Name, err)
			case !c.OK && (!errors.As(err, &se) || se.Path != "unmapped.example.lost"+c.At):
				t.Errorf("%s, %s: %v", document, c.Name, err)
			}
		}
	}
}
