package emitter

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// nameFile is vectors/name-vectors.json, which the Rust crate, config/ and writer/ read too.
type nameFile struct {
	Product struct {
		Accept            []repeatable `json:"accept"`
		RejectByDocuments []repeatable `json:"reject_by_documents"`
		RejectByWriter    []repeatable `json:"reject_by_writer"`
	} `json:"product"`
	Scope, Action, Tenant struct {
		Accept []repeatable `json:"accept"`
		Reject []repeatable `json:"reject"`
	}
	Sender struct {
		MaxBytes int `json:"max_bytes"`
		Cases    []struct {
			Component repeatable `json:"component"`
			Scope     repeatable `json:"scope"`
			OK        bool       `json:"ok"`
		} `json:"cases"`
	} `json:"sender"`
}

func nameVectors(t *testing.T) nameFile {
	t.Helper()
	var f nameFile
	readVectors(t, "name-vectors.json", &f)
	if len(f.Product.Accept) == 0 || len(f.Product.RejectByDocuments) == 0 || len(f.Product.RejectByWriter) == 0 ||
		len(f.Scope.Accept) == 0 || len(f.Scope.Reject) == 0 || len(f.Action.Accept) == 0 || len(f.Action.Reject) == 0 ||
		len(f.Tenant.Accept) == 0 || len(f.Tenant.Reject) == 0 || len(f.Sender.Cases) == 0 {
		t.Fatal("the vector file lost its cases")
	}
	return f
}

func formConfig(t *testing.T) Config {
	t.Helper()
	return Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-dev", Transport: &fakeTransport{}, Table: openTable(t)}
}

// refused checks the code, the reason and the path of a refusal, that its message says the form, and that it does not hold
// the value.
func refused(t *testing.T, err error, reason, path, value string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s %q accepted", path, value)
		return
	}
	r, _ := refusal.Reason(err)
	p, _ := refusal.FieldPath(err)
	if connect.CodeOf(err) != connect.CodeInvalidArgument || r != reason || p != path {
		t.Errorf("%s %q: code %v, reason %q, path %q, want invalid_argument, %q, %q", path, value, connect.CodeOf(err), r, p, reason, path)
	}
	// A short value can be a part of any sentence.
	if len(value) > 8 && strings.Contains(err.Error(), value) {
		t.Errorf("%s: the refusal holds the value: %v", path, err)
	}
}

// says checks that the message of a refusal of a form says the right form.
func says(t *testing.T, err error, form string) {
	t.Helper()
	if err != nil && !strings.Contains(err.Error(), form) {
		t.Errorf("the refusal %q does not say %q", err, form)
	}
}

// verifies: REQ-AUDIT-300, REQ-AUDIT-306
func TestNewRefusesAReleaseThatIsNotASemanticVersion(t *testing.T) {
	var f struct {
		Accept []string `json:"accept"`
		Reject []string `json:"reject"`
	}
	readVectors(t, "semver-vectors.json", &f)
	for _, s := range f.Accept {
		c := formConfig(t)
		c.Release = s
		if _, err := New(c); err != nil {
			t.Errorf("release %q refused: %v", s, err)
		}
	}
	for _, s := range f.Reject {
		c := formConfig(t)
		c.Release = s
		_, err := New(c)
		refused(t, err, "schema", "release", s)
		if s != "" {
			says(t, err, "semantic version")
		}
	}
}

// verifies: REQ-AUDIT-301, REQ-AUDIT-306
func TestNewRefusesAProductThatNoProjectCanBeNamed(t *testing.T) {
	f := nameVectors(t)
	for _, s := range f.Product.Accept {
		c := formConfig(t)
		c.Product = string(s)
		if _, err := New(c); err != nil {
			t.Errorf("product %q refused: %v", s, err)
		}
	}
	for _, s := range append(f.Product.RejectByDocuments, f.Product.RejectByWriter...) {
		c := formConfig(t)
		c.Product = string(s)
		_, err := New(c)
		refused(t, err, "schema", "product", string(s))
		if s != "" {
			says(t, err, "product must be 1 to 64")
		}
	}
}

// verifies: REQ-AUDIT-302, REQ-AUDIT-306
func TestNewRefusesAScopeThatNoLogCanHave(t *testing.T) {
	f := nameVectors(t)
	for _, s := range f.Scope.Accept {
		c := formConfig(t)
		c.Scope = string(s)
		if _, err := New(c); err != nil {
			t.Errorf("scope %q refused: %v", s, err)
		}
	}
	for _, s := range f.Scope.Reject {
		c := formConfig(t)
		c.Scope = string(s)
		_, err := New(c)
		refused(t, err, "schema", "scope", string(s))
		if s != "" {
			says(t, err, "scope must be 1 to 64")
		}
	}
}

// verifies: REQ-AUDIT-303, REQ-AUDIT-306
func TestNewRefusesASenderNameAboveItsBound(t *testing.T) {
	f := nameVectors(t)
	if f.Sender.MaxBytes != senderNameMax {
		t.Fatalf("the vectors say %d bytes, the package %d", f.Sender.MaxBytes, senderNameMax)
	}
	for _, v := range f.Sender.Cases {
		c := formConfig(t)
		c.Component, c.Scope = string(v.Component), string(v.Scope)
		_, err := New(c)
		if v.OK {
			if err != nil {
				t.Errorf("a sender name of %d bytes refused: %v", len(c.Component)+1+len(c.Scope), err)
			}
			continue
		}
		refused(t, err, "bound", "component", c.Component)
		says(t, err, "at most 255 bytes")
	}
}

// verifies: REQ-AUDIT-299
func TestTheSenderNameIsTheActorOfTheRecord(t *testing.T) {
	if got := SenderName("billing", "prod"); got != "billing@prod" {
		t.Fatalf("SenderName = %q", got)
	}
	c := formConfig(t)
	c.Component, c.Scope = "signer", "Prod"
	e, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := e.Record(context.Background(), signEvent)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Actor struct {
			User struct {
				UID string `json:"uid"`
			} `json:"user"`
		} `json:"actor"`
	}
	if err := json.Unmarshal(rec, &got); err != nil {
		t.Fatal(err)
	}
	if e.SenderName() != "signer@Prod" || got.Actor.User.UID != e.SenderName() {
		t.Fatalf("SenderName() = %q, actor.user.uid = %q", e.SenderName(), got.Actor.User.UID)
	}
}

// verifies: REQ-AUDIT-304, REQ-AUDIT-306
func TestATableRefusesAnActionNameNoCatalogueCanHold(t *testing.T) {
	f := nameVectors(t)
	table := func(name string) error {
		_, err := NewTable(
			[]Row{{Name: name, Component: "key", Class: 6003, Activities: []Activity{{ID: 99, Name: "Sign"}}, Outcomes: []Status{StatusSuccess}}},
			map[string]string{DefsName: `{}`, name + ".schema.json": `{"type":"object"}`})
		return err
	}
	for _, s := range f.Action.Accept {
		if err := table(string(s)); err != nil {
			t.Errorf("action %q refused: %v", s, err)
		}
	}
	for _, s := range f.Action.Reject {
		err := table(string(s))
		if err == nil {
			t.Errorf("action %q accepted", s)
			continue
		}
		says(t, err, "the action name of row 0 must be two or more lower-case words joined by dots")
		if len(s) > 2 && strings.Contains(err.Error(), string(s)) {
			t.Errorf("the refusal holds the name: %v", err)
		}
	}
}

// verifies: REQ-AUDIT-305, REQ-AUDIT-306
func TestACallRefusesATenantThatIsNotATenantID(t *testing.T) {
	f := nameVectors(t)
	tr := &fakeTransport{}
	c := formConfig(t)
	c.Transport = tr
	e, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, s := range f.Tenant.Accept {
		ev := signEvent
		ev.Tenant = string(s)
		if _, _, err := e.Message(ctx, ev); err != nil {
			t.Errorf("tenant %q refused: %v", s, err)
		}
	}
	calls := map[string]func(Event) error{
		"Emit":         func(ev Event) error { return e.Emit(ctx, ev) },
		"EmitRequired": func(ev Event) error { return e.EmitRequired(ctx, ev) },
		"EmitBlocking": func(ev Event) error { return e.EmitBlocking(ctx, ev) },
		"Message":      func(ev Event) error { _, _, err := e.Message(ctx, ev); return err },
		"Record":       func(ev Event) error { _, _, err := e.Record(ctx, ev); return err },
		"BuildRecord": func(ev Event) error {
			_, err := BuildRecord(RecordInput{Product: "example", Component: "key", Scope: "dev", Release: "1.0.0", UID: "u", Event: ev})
			return err
		},
	}
	for name, call := range calls {
		for _, s := range f.Tenant.Reject {
			ev := signEvent
			ev.Tenant = string(s)
			err := call(ev)
			t.Run(name, func(t *testing.T) {
				refused(t, err, "schema", "tenant", string(s))
				says(t, err, "tenant must be empty or a tenant id")
			})
		}
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages sent", len(tr.reqs))
	}
}

// The tenant of a subject, whose pseudonym key is used, is held to the same form, before the Mac is asked.
//
// verifies: REQ-AUDIT-305, REQ-AUDIT-306
func TestACallRefusesASubjectTenantThatIsNotATenantID(t *testing.T) {
	f := nameVectors(t)
	c := formConfig(t)
	e, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range f.Tenant.Reject {
		ev := signEvent
		ev.Subject = &Subject{Tenant: string(s), Kind: "user", Value: "someone"}
		_, _, err := e.Record(context.Background(), ev)
		refused(t, err, "schema", "subject.tenant", string(s))
		says(t, err, "tenant must be empty or a tenant id")
	}
	for _, s := range f.Tenant.Accept {
		ev := signEvent
		ev.Subject = &Subject{Tenant: string(s), Kind: "user", Value: "someone"}
		// This emitter has no Mac, so an accepted subject is refused for that and not for its tenant.
		_, _, err := e.Record(context.Background(), ev)
		if p, _ := refusal.FieldPath(err); p == "subject.tenant" {
			t.Errorf("tenant %q refused: %v", s, err)
		}
	}
}

// A best-effort fact that is refused for its tenant is lost. No record may name that word, so the loss is counted in the
// operator's own total, where the next record of the operator reports it.
//
// verifies: REQ-AUDIT-307
func TestALossOfATenantThatIsNotATenantIDIsTheOperators(t *testing.T) {
	tr := &fakeTransport{}
	e := tickingEmitter(t, tr)
	ctx := context.Background()
	for _, s := range []string{"ACME", "-", "a b"} {
		if err := e.Emit(ctx, forTenant(s)); err == nil {
			t.Fatalf("tenant %q accepted", s)
		}
	}
	e.mu.Lock()
	kept := len(e.lost)
	e.mu.Unlock()
	if kept != 1 || e.Lost() != 3 {
		t.Fatalf("%d totals kept and %d lost, want 1 and 3", kept, e.Lost())
	}
	if err := e.Emit(ctx, forTenant("")); err != nil {
		t.Fatal(err)
	}
	if n, ok := lostOf(t, tr.reqs[0]); !ok || n.total != 3 {
		t.Fatalf("the operator's record carries %+v (present %v), want 3", n, ok)
	}
}

// SendMessage takes the bytes of a message that was stored earlier as they are: it does not hold their tenant to the form
// of a call, so that an outbox can be emptied.
//
// verifies: REQ-AUDIT-305
func TestSendMessageDoesNotCheckTheTenantOfAStoredMessage(t *testing.T) {
	tr := &fakeTransport{}
	c := formConfig(t)
	c.Transport = tr
	e, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	ev := signEvent
	ev.Tenant = "acme"
	payload, id, err := e.Message(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	stored := bytes.Replace(payload, []byte(`"tenant_uid":"acme"`), []byte(`"tenant_uid":"Acme"`), 1)
	if bytes.Equal(stored, payload) {
		t.Fatal("the record names no tenant")
	}
	if err := e.SendMessage(context.Background(), id, stored); err != nil {
		t.Fatal(err)
	}
}
