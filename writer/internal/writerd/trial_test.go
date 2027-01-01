package writerd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	audit "github.com/truvity/audit/emitter"
)

// trialOf is a trial over the documents of the environment.
func trialOf(t *testing.T, e *env) *Trial {
	t.Helper()
	tr, err := NewTrial(context.Background(), TrialConfig{Scope: testScope, Project: testProject, Documents: e.docs})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// A trial and the running writer take and refuse the same messages, with the same reason and path: each message is given to
// both, and the trial's verdict is compared with the writer's quarantine report.
//
// verifies: REQ-AUDIT-310
func TestATrialJudgesAsTheRunningWriterDoes(t *testing.T) {
	e := newEnv(t)
	e.metered()
	em := usageEmitter(t)
	plain := emitterOf(t, e)
	metadata := func(r map[string]any) map[string]any { return r["metadata"].(map[string]any) }
	good := func() message { return usageMessage(t, em, "acme", nil, twoUses()...) }

	old, err := audit.New(audit.Config{Product: testProject, Component: "key", Scope: testScope, Release: "0.0.0-dev",
		Transport: dummyTransport{}, Table: openAuditTable(t), Now: func() time.Time { return time.Now().Add(-15 * 24 * time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]message{
		"a record":                newMessage(t, plain, "key.sign", "acme"),
		"a message with usage":    good(),
		"an unknown action":       newMessage(t, plain, "key.nothing", "acme"),
		"another product":         asProduct(t, newMessage(t, plain, "key.sign", "acme"), "billing"),
		"a release":               withRecord(t, good(), func(r map[string]any) { metadata(r)["product"].(map[string]any)["version"] = "next" }),
		"too old":                 newMessage(t, old, "key.sign", "acme"),
		"an undeclared meter":     withEvent(t, good(), 0, func(ev map[string]any) { ev["type"] = "example.sign.unknown" }),
		"a payload of no emitter": {audit.NewUUIDv7(time.Now()), []byte("hello")},
	}
	tr := trialOf(t, e)
	want := map[string]Verdict{}
	for name, m := range cases {
		v, err := tr.Judge(m.uid, "key@"+testScope, m.rec)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want[name] = v
	}
	e.start()
	for _, m := range cases {
		e.push(m)
	}
	wait(t, "every message to be acknowledged", func() bool { return e.tr.ackedCount() == len(cases) })

	reports := map[string]Verdict{}
	files, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // a test path under a temporary directory
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var rep struct{ UID, Reason, Path string }
		if err != nil || json.Unmarshal(raw, &rep) != nil {
			continue // the directory of the parts
		}
		reports[rep.UID] = Verdict{rep.Reason, rep.Path}
	}
	for name, m := range cases {
		if got := reports[m.uid]; got != want[name] {
			t.Errorf("%s: the writer reports %+v, the trial says %+v", name, got, want[name])
		}
		if taken := name == "a record" || name == "a message with usage"; want[name].Refused() == taken {
			t.Errorf("%s: %+v", name, want[name])
		}
	}
}

// A validation that never finishes is bounded: the trial refuses as the writer does at its last attempt, and it does not
// judge at all while earlier ones are still running.
//
// verifies: REQ-AUDIT-315
func TestATrialBoundsTheTimeOfAValidation(t *testing.T) {
	e := newEnv(t)
	m := newMessage(t, emitterOf(t, e), "key.sign", "acme")
	tr := trialOf(t, e)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	tr.s.chk.budget = 10 * time.Millisecond
	tr.s.chk.valid = func(string, []byte) error { <-release; return nil }

	v, err := tr.Judge(m.uid, "key@"+testScope, m.rec)
	if err != nil || v != (Verdict{reasonSchema, "record"}) {
		t.Fatalf("%+v, %v", v, err)
	}
	// Three of the four allowed are running now: one more, and no other is started.
	if _, err := tr.Judge(m.uid, "key@"+testScope, m.rec); !errors.Is(err, ErrNotJudged) {
		t.Fatalf("with validations stuck: %v", err)
	}
}
