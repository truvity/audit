package writerd

import (
	"context"
	"testing"
	"time"

	audit "github.com/truvity/audit/emitter"
)

// verifies: REQ-AUDIT-346
//
// The oldest message that SendMessage still sends, 13 days old, is inside the writer's window of 14 days, with a day to spare
// for the queue. Past the window the writer refuses it as stale.
func TestTheWriterTakesTheOldestMessageThatARelayStillSends(t *testing.T) {
	e := newEnv(t)
	e.metered()
	built := time.Now()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	for _, c := range []struct {
		name string
		age  time.Duration
		want Verdict
	}{
		{"as old as SendMessage takes", audit.OccurredAtMaxAge, Verdict{}},
		{"after 23 hours in the queue", audit.OccurredAtMaxAge + 23*time.Hour, Verdict{}},
		{"past the window", seenFor + time.Minute, Verdict{reasonStale, "time"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr, err := NewTrial(context.Background(), TrialConfig{Scope: testScope, Project: testProject, Documents: e.docs,
				Now: func() time.Time { return built.Add(c.age) }})
			if err != nil {
				t.Fatal(err)
			}
			v, err := tr.Judge(m.uid, "key@"+testScope, m.rec)
			if err != nil || v != c.want {
				t.Fatalf("%+v, %v, want %+v", v, err, c.want)
			}
		})
	}
}
