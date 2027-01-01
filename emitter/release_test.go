package emitter

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

// noReleaseEmitter is occurredEmitter but for the release, which it has none of on purpose.
func noReleaseEmitter(t *testing.T, tr *fakeTransport, keys Mac) *Emitter {
	t.Helper()
	cfg := occurredEmitter(t, tr, keys).cfg
	cfg.Release, cfg.NoRelease = "", true
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func releaseEvent(release string) Event {
	ev := signEvent
	ev.Release = release
	ev.Subject = &Subject{Tenant: "acme", Kind: "person", Value: "person-1"}
	return ev
}

// The release of an event is the record's; without one it is the configured release. A stored message keeps it.
func TestAnEventMayNameItsRelease(t *testing.T) {
	tr := &fakeTransport{}
	e := occurredEmitter(t, tr, &fakeKeys{mac: testMAC()})
	for release, want := range map[string]string{"": "0.0.0-test", "2.3.4": "2.3.4"} {
		payload, id, err := e.Message(context.Background(), releaseEvent(release))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(payload, []byte(`"product":{"name":"example","version":"`+want+`"}`)) {
			t.Fatalf("release %q: %s", release, payload)
		}
		tr.reqs = nil
		if err := noReleaseEmitter(t, tr, nil).SendMessage(context.Background(), id, payload); err != nil {
			t.Fatal(err)
		}
		if len(tr.reqs) != 1 || !bytes.Equal(tr.reqs[0].GetMessage().GetPayload(), payload) {
			t.Fatal("the stored message did not go out as it is")
		}
	}
}

// The release of an event is held to the form of the configured one, before the Mac is asked and anything is sent. The corpus is
// the one that holds the configuration.
func TestTheReleaseOfAnEventIsASemanticVersion(t *testing.T) {
	var f struct {
		Accept []string `json:"accept"`
		Reject []string `json:"reject"`
	}
	readVectors(t, "semver-vectors.json", &f)
	e := occurredEmitter(t, &fakeTransport{}, &fakeKeys{mac: testMAC()})
	for _, s := range f.Accept {
		if _, _, err := e.Record(context.Background(), releaseEvent(s)); err != nil {
			t.Errorf("release %q refused: %v", s, err)
		}
	}
	tr, keys := &fakeTransport{}, &fakeKeys{mac: testMAC()}
	e = occurredEmitter(t, tr, keys)
	for _, s := range f.Reject {
		if s == "" {
			continue // none: the configured one
		}
		err := e.EmitRequired(context.Background(), releaseEvent(s))
		wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "release")
	}
	err := e.EmitRequired(context.Background(), releaseEvent("1.0.0-"+strings.Repeat("a", StringMax)))
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "bound", "release")
	if len(tr.reqs) != 0 || len(keys.reqs) != 0 {
		t.Fatal("something was sent, or the Mac was asked")
	}
}

// An emitter has no release only when its host says so, and then every event must carry one.
func TestAnEmitterWithoutARelease(t *testing.T) {
	tr, keys := &fakeTransport{}, &fakeKeys{mac: testMAC()}
	cfg := occurredEmitter(t, tr, keys).cfg
	cfg.Release = ""
	_, err := New(cfg)
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "release")
	cfg.Release, cfg.NoRelease = "1.0.0", true
	_, err = New(cfg)
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "release")

	e := noReleaseEmitter(t, tr, keys)
	err = e.EmitRequired(context.Background(), releaseEvent(""))
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "release")
	_, _, err = e.Message(context.Background(), releaseEvent(""))
	wantOriginalRefusal(t, err, connect.CodeInvalidArgument, "schema", "release")
	if len(tr.reqs) != 0 || len(keys.reqs) != 0 {
		t.Fatal("something was sent, or the Mac was asked")
	}
	if err := e.EmitRequired(context.Background(), releaseEvent("2.3.4")); err != nil || len(tr.reqs) != 1 {
		t.Fatalf("%v, %d sent", err, len(tr.reqs))
	}
}
