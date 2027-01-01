package emitter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// A product tests its own table, its examples and the domains of its values with its own vectors. These tests hold the
// emitter to a closed table of one action (closedTable).

// verifies: REQ-AUDIT-022
func TestTheEmitterRefusesAnActionThatIsNotInTheTable(t *testing.T) {
	tr := &fakeTransport{}
	e, err := New(Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", Transport: tr, Table: closedTable(t), Now: func() time.Time { return fixedNow }})
	if err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]Action{
		"a name that is no row":        {Name: "key.open", ClassUID: 6003, ActivityID: 99, ActivityName: "Open"},
		"another class than the row":   {Name: "key.sign", ClassUID: 3004, ActivityID: 99, ActivityName: "Sign"},
		"another activity":             {Name: "key.sign", ClassUID: 6003, ActivityID: 1},
		"another name of the activity": {Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Open"},
	} {
		for how, emit := range map[string]func(context.Context, Event) error{
			"Emit": e.Emit, "EmitRequired": e.EmitRequired, "EmitBlocking": e.EmitBlocking, "EmitBlockingBestEffort": e.EmitBlockingBestEffort,
		} {
			ev := Event{Action: a, Status: StatusSuccess}
			if a.ClassUID == 6003 {
				ev.Caller, ev.Operation = "signer", "Sign"
			}
			err := emit(context.Background(), ev)
			r, _ := refusal.Reason(err)
			if p, _ := refusal.FieldPath(err); err == nil || r != "schema" || !strings.HasPrefix(p, "action") {
				t.Errorf("%s, %s: err = %v at %q, want the refusal schema at action", name, how, err, p)
			}
		}
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages reached the transport", len(tr.reqs))
	}
}

// verifies: REQ-AUDIT-099
//
// An event whose record the schema of its action refuses is not emitted: a member the row lacks, a required member
// missing, a value of the wrong shape. The refusal is invalid_argument, names the path and never the value, and nothing
// reaches the transport.
func TestTheEmitterRefusesARecordThatDoesNotValidateBeforeItEmitsIt(t *testing.T) {
	tr := &fakeTransport{}
	e, err := New(Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", Transport: tr, Table: closedTable(t), Now: func() time.Time { return fixedNow }})
	if err != nil {
		t.Fatal(err)
	}
	sign := Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"}
	good := map[string]any{"purpose": "token-signing", "key_id": "k1", "caller": "signer"}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for a, b := range good {
			m[a] = b
		}
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
	for name, s := range map[string]map[string]any{
		"a member the row lacks":    with("extra", "x"),
		"a required member missing": with("key_id", nil),
		"a name with a space":       with("key_id", "a secret value"),
		"an integer for a string":   with("purpose", int64(7)),
	} {
		err := e.Emit(context.Background(), Event{Action: sign, Status: StatusSuccess, ProductObject: s, Caller: "signer", Operation: "Sign"})
		var ce *connect.Error
		if r, _ := refusal.Reason(err); err == nil || r != "schema" || !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v", name, err)
			continue
		}
		if p, _ := refusal.FieldPath(err); strings.Contains(p, "secret") {
			t.Errorf("%s: the path %q holds a value", name, p)
		}
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("%d messages reached the transport", len(tr.reqs))
	}
	if err := e.Emit(context.Background(), Event{Action: sign, Status: StatusSuccess, ProductObject: good, Caller: "signer", Operation: "Sign"}); err != nil {
		t.Fatalf("a record that validates is emitted: %v", err)
	}
	if len(tr.reqs) != 1 {
		t.Fatalf("%d messages reached the transport", len(tr.reqs))
	}
}

// verifies: REQ-AUDIT-186
//
// The note of lost facts is part of the record, so the schema covers it: after a failure the next record carries
// unmapped.<product>.lost, and the emitter's own validation accepts the record that carries it.
func TestTheRecordThatCarriesTheNoteOfLostFactsValidates(t *testing.T) {
	tr := &fakeTransport{}
	e, err := New(Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", Transport: tr, Table: closedTable(t), Now: func() time.Time { return fixedNow }})
	if err != nil {
		t.Fatal(err)
	}
	sign := Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"}
	good := map[string]any{"purpose": "token-signing", "key_id": "k1", "caller": "signer"}
	e.recordLoss("", fixedNow.UnixMilli(), 1)
	if err := e.Emit(context.Background(), Event{Action: sign, Status: StatusSuccess, ProductObject: good, Caller: "signer", Operation: "Sign"}); err != nil {
		t.Fatalf("a record with the note: %v", err)
	}
	if len(tr.reqs) != 1 || !bytes.Contains(tr.reqs[0].GetMessage().GetPayload(), []byte(`"lost":{"process":`)) {
		t.Fatalf("the record does not carry the note: %v", tr.reqs)
	}
}

// verifies: REQ-AUDIT-090, REQ-AUDIT-099
//
// A verified workload caller (record 0038) is the actor of the record: its canonical name in clear, type 4, and the issuer that
// verified it is an optional member of the product object. The member is present, absent or malformed; a malformed one is
// refused with the path of the member and never its value. The transport's name of the peer stays src_endpoint.name.
func TestAVerifiedWorkloadCallerIsTheActorAndTheIssuerIsAnOptionalMember(t *testing.T) {
	const name = "spiffe://example.org/k8s/prod/ns/billing/sa/api"
	sign := Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"}
	object := func(issuer any) map[string]any {
		m := map[string]any{"purpose": "token-signing", "key_id": "k1", "caller": "signer"}
		if issuer != nil {
			m["issuer"] = issuer
		}
		return m
	}
	emit := func(t *testing.T, verified string, issuer any) (*fakeTransport, error) {
		t.Helper()
		tr := &fakeTransport{}
		e, err := New(Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", Transport: tr, Table: closedTable(t), Now: func() time.Time { return fixedNow }})
		if err != nil {
			t.Fatal(err)
		}
		err = e.Emit(context.Background(), Event{Action: sign, Status: StatusSuccess, ProductObject: object(issuer), Caller: "signer", Operation: "Sign", VerifiedCaller: verified})
		return tr, err
	}
	type record struct {
		Actor struct {
			User struct {
				UID    string `json:"uid"`
				TypeID int    `json:"type_id"`
			} `json:"user"`
		} `json:"actor"`
		Src struct {
			Name string `json:"name"`
		} `json:"src_endpoint"`
		Unmapped struct {
			Example map[string]any `json:"example"`
		} `json:"unmapped"`
	}
	for name2, issuer := range map[string]any{"the issuer present": "https://issuer.example/oidc", "the issuer absent": nil} {
		t.Run(name2, func(t *testing.T) {
			tr, err := emit(t, name, issuer)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if len(tr.reqs) != 1 {
				t.Fatalf("%d messages reached the transport", len(tr.reqs))
			}
			var r record
			if err := json.Unmarshal(tr.reqs[0].GetMessage().GetPayload(), &r); err != nil {
				t.Fatal(err)
			}
			if r.Actor.User.UID != name || r.Actor.User.TypeID != UserTypeWorkload {
				t.Errorf("actor = %+v, want the canonical name and type 4", r.Actor.User)
			}
			if r.Src.Name != "signer" {
				t.Errorf("src_endpoint.name = %q, want the transport's name", r.Src.Name)
			}
			if got, ok := r.Unmapped.Example["issuer"]; ok != (issuer != nil) || (ok && got != issuer) {
				t.Errorf("issuer = %v (present %v), want %v", got, ok, issuer)
			}
		})
	}
	t.Run("without a verified caller the actor is the component", func(t *testing.T) {
		tr, err := emit(t, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		var r record
		if err := json.Unmarshal(tr.reqs[0].GetMessage().GetPayload(), &r); err != nil {
			t.Fatal(err)
		}
		if r.Actor.User.UID != "key@dev" || r.Actor.User.TypeID != 3 {
			t.Errorf("actor = %+v", r.Actor.User)
		}
	})
	for name2, issuer := range map[string]any{
		"an issuer with a space":     "an issuer",
		"an empty issuer":            "",
		"an issuer of 257 bytes":     strings.Repeat("a", 257),
		"an issuer that is a number": int64(7),
		"an issuer that is e-mail":   "alice@example.com",
	} {
		t.Run(name2, func(t *testing.T) {
			tr, err := emit(t, name, issuer)
			var ce *connect.Error
			if r, _ := refusal.Reason(err); err == nil || r != "schema" || !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
				t.Fatalf("err = %v", err)
			}
			// An e-mail shape is refused before the schema, by the check of the product object, which shows no member name.
			want := "unmapped.example.issuer"
			if name2 == "an issuer that is e-mail" {
				want = "unmapped.example.*"
			}
			if p, _ := refusal.FieldPath(err); p != want {
				t.Errorf("path = %q", p)
			}
			if strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "an issuer") {
				t.Errorf("the error holds a value: %v", err)
			}
			if len(tr.reqs) != 0 {
				t.Errorf("%d messages reached the transport", len(tr.reqs))
			}
		})
	}
	for name2, verified := range map[string]string{
		"a pseudonym":        "p1.202611.AAAAAAAAAAAAAAAAAAAAAA",
		"a component name":   "key@dev",
		"an e-mail address":  "alice@example.com",
		"a malformed name":   "spiffe://example.org/k8s/prod/ns/billing",
		"a wildcard":         "spiffe://example.org/k8s/prod/ns/*/sa/api",
		"a name of the cap+": "spiffe://" + strings.Repeat("a.", 130) + "org/k8s/prod/ns/billing/sa/api",
	} {
		t.Run("a verified caller that is "+name2, func(t *testing.T) {
			tr, err := emit(t, verified, "https://issuer.example/oidc")
			var ce *connect.Error
			if r, _ := refusal.Reason(err); err == nil || r != "schema" || !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
				t.Fatalf("err = %v", err)
			}
			if p, _ := refusal.FieldPath(err); p != "actor.user.uid" {
				t.Errorf("path = %q, want actor.user.uid", p)
			}
			if strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "AAAA") || strings.Contains(err.Error(), "spiffe") {
				t.Errorf("the error holds a value: %v", err)
			}
			if len(tr.reqs) != 0 {
				t.Errorf("%d messages reached the transport", len(tr.reqs))
			}
		})
	}
}

// verifies: REQ-AUDIT-090
//
// A receiving gate's refusal of a caller it could not verify names no verified caller (record 0039): with UnverifiedCaller the actor
// is `unknown` with type 0, and src_endpoint.name and the status are the event's. The emitter takes it only on class 6003 API
// Activity with the status Failure, and never beside a VerifiedCaller; any other use is refused with the reason schema and the
// path actor.user.uid, and nothing reaches the transport. The zero value changes nothing: the actor is the component, or the
// verified caller.
func TestAGatesRefusalOfAnUnverifiedCallerNamesTheUnknownActor(t *testing.T) {
	const name = "spiffe://example.org/k8s/prod/ns/billing/sa/api"
	sign := Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"}
	signin := Action{Name: "session.signin", ClassUID: 3002, ActivityID: 1}
	emit := func(t *testing.T, table *Table, ev Event) (*fakeTransport, error) {
		t.Helper()
		tr := &fakeTransport{}
		e, err := New(Config{Product: "example", Component: "key", Scope: "dev", Release: "0.0.0-test", Transport: tr, Table: table, Now: func() time.Time { return fixedNow }})
		if err != nil {
			t.Fatal(err)
		}
		return tr, e.Emit(context.Background(), ev)
	}
	refusalOf := func(verified string) Event {
		return Event{Action: sign, Status: StatusFailure, StatusCode: "signature", Caller: "signer", Operation: "Sign", VerifiedCaller: verified}
	}
	for _, tc := range []struct {
		name  string
		ev    Event
		actor string // the actor.user of the record
	}{
		{"the refusal of a gate", func() Event { ev := refusalOf(""); ev.UnverifiedCaller = true; return ev }(), `"actor":{"user":{"type_id":0,"uid":"unknown"}}`},
		{"the zero value on a failure", refusalOf(""), `"actor":{"user":{"type_id":3,"uid":"key@dev"}}`},
		{"the zero value beside a verified caller", refusalOf(name), `"actor":{"user":{"type_id":4,"uid":"` + name + `"}}`},
		{"the zero value on a success", Event{Action: sign, Status: StatusSuccess, Caller: "signer", Operation: "Sign"}, `"actor":{"user":{"type_id":3,"uid":"key@dev"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := emit(t, openTable(t), tc.ev)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if len(tr.reqs) != 1 {
				t.Fatalf("%d messages reached the transport", len(tr.reqs))
			}
			rec := tr.reqs[0].GetMessage().GetPayload()
			if !bytes.Contains(rec, []byte(tc.actor)) {
				t.Errorf("record = %s, want %s", rec, tc.actor)
			}
			if !bytes.Contains(rec, []byte(`"src_endpoint":{"name":"signer"}`)) {
				t.Errorf("src_endpoint.name is not the transport's name: %s", rec)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		table *Table
		ev    Event
	}{
		{"beside a verified caller", openTable(t), refusalOf(name)},
		{"on a success", openTable(t), Event{Action: sign, Status: StatusSuccess, Caller: "signer", Operation: "Sign"}},
		{"on class 3002 Authentication", authTable(t), Event{Action: signin, Status: StatusFailure, StatusCode: "signature"}},
	} {
		t.Run("an unverified caller "+tc.name, func(t *testing.T) {
			tc.ev.UnverifiedCaller = true
			tr, err := emit(t, tc.table, tc.ev)
			var ce *connect.Error
			if r, _ := refusal.Reason(err); err == nil || r != "schema" || !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
				t.Fatalf("err = %v", err)
			}
			if p, _ := refusal.FieldPath(err); p != "actor.user.uid" {
				t.Errorf("path = %q, want actor.user.uid", p)
			}
			if strings.Contains(err.Error(), "spiffe") {
				t.Errorf("the error holds a value: %v", err)
			}
			if len(tr.reqs) != 0 {
				t.Errorf("%d messages reached the transport", len(tr.reqs))
			}
		})
	}
	// Without the flag, the same Authentication failure is the component's own record, with `unknown` only in its user.
	tr, err := emit(t, authTable(t), Event{Action: signin, Status: StatusFailure, StatusCode: "signature"})
	if err != nil || len(tr.reqs) != 1 || !bytes.Contains(tr.reqs[0].GetMessage().GetPayload(), []byte(`"actor":{"user":{"type_id":3,"uid":"key@dev"}}`)) {
		t.Fatalf("the zero value on class 3002: err = %v, requests = %d", err, len(tr.reqs))
	}
}
