package emitter_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/conformance"
)

// SendOwnMessage refuses each member of a record that names another than the emitter, and sends nothing. The kit holds the
// names that a library can be configured to write; these are the members that only a payload made by hand can differ in.
func TestSendOwnMessageTakesOnlyItsOwn(t *testing.T) {
	ctx := context.Background()
	sink := &conformance.Sink{}
	cfg, err := conformance.Config(sink)
	if err != nil {
		t.Fatal(err)
	}
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := emitter.NewUUIDv7(conformance.Time)
	rec, _, err := e.Record(ctx, emitter.Event{
		Action: emitter.Action{Name: conformance.ActionCall, ClassUID: 6003, ActivityID: 99, ActivityName: "Call"},
		Status: emitter.StatusSuccess, MessageID: id, Caller: "peer-a", Operation: "read",
	})
	if err != nil {
		t.Fatal(err)
	}
	with := func(member string, value any) []byte {
		v, err := emitter.ParseJSON(rec)
		if err != nil {
			t.Fatal(err)
		}
		root := v.(map[string]any)
		root[member] = value
		b, err := emitter.Canonical(root)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	notAnObject, err := emitter.EncodePayload(rec, [][]byte{[]byte("[]")})
	if err != nil {
		t.Fatal(err)
	}
	const other = conformance.OtherComponent
	for name, c := range map[string]struct {
		payload       []byte
		reason, field string
	}{
		"an application of another": {with("application", map[string]any{"name": other}), "rule", "application.name"},
		"a service of another":      {with("service", map[string]any{"name": other}), "rule", "service.name"},
		"a service with no name":    {with("service", "x"), "rule", "service.name"},
		"another product's object":  {with("unmapped", map[string]any{"elsewhere": map[string]any{}}), "rule", "unmapped"},
		"a second product object": {
			with("unmapped", map[string]any{conformance.Product: map[string]any{}, "elsewhere": map[string]any{}}), "rule", "unmapped",
		},
		"a verified caller as the actor": {
			with("actor", map[string]any{"user": map[string]any{
				"type_id": int64(emitter.UserTypeWorkload), "uid": "spiffe://example.org/k8s/a/ns/b/sa/c",
			}}), "rule", "actor.user.uid",
		},
		"a usage event that is no object": {notAnObject, "envelope", "event"},
		"no payload of the library's":     {[]byte("x"), "envelope", "version"},
	} {
		t.Run(name, func(t *testing.T) {
			err := e.SendOwnMessage(ctx, id, c.payload)
			reason, _ := refusal.Reason(err)
			field, _ := refusal.FieldPath(err)
			if reason != c.reason || field != c.field {
				t.Fatalf("the refusal is %q at %q (%v), want %q at %q", reason, field, connect.CodeOf(err), c.reason, c.field)
			}
			if n := len(sink.Take()); n != 0 {
				t.Fatalf("%d messages were sent", n)
			}
		})
	}
	if err := e.SendOwnMessage(ctx, id, rec); err != nil || len(sink.Take()) != 1 {
		t.Fatalf("its own message: %v", err)
	}
}
