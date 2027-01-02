package writerd

import (
	"context"
	"fmt"
	"strings"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// senderLines are the lines of the log that name an accepted sender.
func senderLines(log string) []string {
	var out []string
	for line := range strings.Lines(log) {
		if strings.Contains(line, "the writer accepted the first record of a sender") {
			out = append(out, strings.TrimSuffix(line, "\n"))
		}
	}
	return out
}

func TestTheWriterNamesEachSenderOnce(t *testing.T) {
	e := newEnv(t)
	s := e.direct(t)
	emitter := func(component string) *audit.Emitter {
		em, err := audit.New(audit.Config{Product: testProject, Component: component, Scope: testScope, Release: "0.0.0-dev", Transport: dummyTransport{}, Table: openAuditTable(t)})
		if err != nil {
			t.Fatal(err)
		}
		return em
	}
	key, store := emitter("key"), emitter("store")
	from := func(sender string, m message) {
		ds := deliveries(m)
		ds[0].Emitter = sender + "@" + testScope
		if err := s.processBatch(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}

	logged := productionLog(t, func() {
		from("key", newMessage(t, key, "key.sign", "acme"))
		from("store", newMessage(t, store, "key.sign", "globex"))
		from("key", newMessage(t, key, "key.sign", "acme"))
	})

	if got := recordUIDs(logEntries(t, e.logDir())); len(got) != 3 {
		t.Fatalf("records = %v, want 3", got)
	}
	lines := senderLines(logged)
	if len(lines) != 2 {
		t.Fatalf("lines = %q, want one for each of the two senders", lines)
	}
	for i, sender := range []string{"key@" + testScope, "store@" + testScope} {
		_, values, _ := strings.Cut(lines[i], "of a sender ")
		if want := "emitter=" + sender + " project=" + testProject + " scope=" + testScope; !strings.Contains(lines[i], " INFO ") || values != want {
			t.Errorf("line %d = %q, want INFO and %q and nothing more", i, lines[i], want)
		}
		for name, expr := range logRules(t) {
			if selects(t, expr, lines[i]) {
				t.Errorf("the alert %s selects the line %q", name, lines[i])
			}
		}
	}
}

func TestARefusedMessageNamesNoSender(t *testing.T) {
	e := newEnv(t)
	s := e.direct(t)
	m := newMessage(t, emitterAt(t, s.now), "key.sign", "acme")
	ds := deliveries(m)
	ds[0].Emitter = "other@" + testScope // not the actor of the record
	logged := productionLog(t, func() {
		if err := s.processBatch(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	})
	if lines := senderLines(logged); len(lines) != 0 {
		t.Fatalf("lines = %q, want none for a refused message", lines)
	}
}

func TestTheRememberedSendersAreBounded(t *testing.T) {
	s := &Server{senders: map[string]struct{}{}}
	logged := productionLog(t, func() {
		for i := range maxSenders + 5 {
			s.noteSender(fmt.Sprintf("c%d@%s", i, testScope))
		}
		s.noteSender(strings.Repeat("a", maxSenderName+1))
	})
	if n := len(senderLines(logged)); n != maxSenders || len(s.senders) != maxSenders {
		t.Fatalf("%d lines and %d names, want %d of each", n, len(s.senders), maxSenders)
	}
}
