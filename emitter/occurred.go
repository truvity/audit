package emitter

import (
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// The bounds of the time of an action that an event carries (record 0046), against the emitter's clock.
const (
	// OccurredAtMaxAge is how far behind the clock Event.OccurredAt may be, and how far the id of a message that SendMessage
	// sends may be (record 0050). The writer quarantines after 14 days, where the product does not see it: one day is the margin.
	OccurredAtMaxAge = 13 * 24 * time.Hour
	// OccurredAtMaxAhead is how far ahead of the clock Event.OccurredAt may be.
	OccurredAtMaxAhead = 2 * time.Minute
)

// recordTime is the time of the record of an event that is built at the clock now: Event.OccurredAt when the event carries
// it, and now otherwise. It holds the caller's message id to that time (record 0034), and the time to the bounds of record
// 0046, in whole milliseconds, as a record holds them. Every refusal is failed_precondition and holds no value.
func recordTime(ev Event, now time.Time) (time.Time, error) {
	if ev.OccurredAt.IsZero() {
		if ev.MessageID == "" {
			return now, nil
		}
		return now, CheckMessageID(ev.MessageID, now)
	}
	if ev.MessageID == "" {
		return now, refusal.New(connect.CodeFailedPrecondition, "occurred_at", "message_id")
	}
	if err := CheckMessageID(ev.MessageID, ev.OccurredAt); err != nil {
		return now, err
	}
	at, clock := ev.OccurredAt.UnixMilli(), now.UnixMilli()
	if at < clock-OccurredAtMaxAge.Milliseconds() {
		return now, refusal.New(connect.CodeFailedPrecondition, "occurred_at", "occurred_at.past")
	}
	if at > clock+OccurredAtMaxAhead.Milliseconds() {
		return now, refusal.New(connect.CodeFailedPrecondition, "occurred_at", "occurred_at.future")
	}
	return ev.OccurredAt, nil
}
