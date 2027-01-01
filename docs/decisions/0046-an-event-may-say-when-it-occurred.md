# 0046. An event may say when it occurred, so that a use is recorded with one later call

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Partly supersedes [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md): the outbox holds the built message, and the relay never builds one. Partly supersedes [0035](0035-the-message-id-is-made-when-the-message-is-built.md): the id is made when the message is built. Partly superseded by [0050](0050-when-a-product-may-use-an-outbox.md): the required call is no longer the rule for every effect that can be undone or repeated. Built: the new reason is `occurred_at` ([emitters](../reference/emitters.md#an-event-that-says-when-it-occurred)). Partly superseded by [0052](0052-audit-receiver-the-service-every-product-reports-to.md): for a caller of the receiver, `metadata.product.version` is the release that did the action.

## Context

- **What a product does today when its effect cannot be undone.** Inside the transaction of the action it builds the whole message with the emitter, stores the bytes in an outbox row, and a relay sends them later ([0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)).
- **That ties the product's transaction to the emitter.** A product in Go links the emitter. Any other product asks a program beside it. While that program is down, the product cannot build the message, so it cannot commit the action.
- **The rule behind it is narrower than its solution.** The writer compares the id with the record's time, and both with a window of 14 days. It does not ask when the message was built. The emitter takes its own clock for the record's time, and an event has no place for another one. That alone is why a later build fails.

## Decision

- **An event may carry the time at which the action occurred.** It is optional, and only valid together with a message id of the caller. Without it the emitter takes its clock, as today.
- **The product stores a plain row in the transaction of the action:** the id, the time, and what happened (for a use: the customer, the meter and the amount). It needs no emitter for that.
- **A relay makes one call later.** The emitter builds the record and its usage events from the row, with the given time as the record's time, and sends the message.

### What the emitter refuses

- **An id more than two minutes from the given time,** as today with its clock: reason `message_id`, path `message_id.time`. So the id and the time are both made at the action, and never at an earlier reservation.
- **A time more than 13 days before the emitter's clock.** The writer quarantines after 14 days, where the product does not see it. One day is the margin.
- **A time more than two minutes after the emitter's clock.**
- **A time without a message id.**

The reason of the last three is new and closed. Its name is settled with the code.

### What the product keeps to

- **The relay builds from the row alone,** the same for each try: the same id, the same time, the same usage events in the same order. The writer drops a repeat by its id and does not compare the bytes, so the first one that was stored counts. Usage events that a crash split from their record are matched by their place in the message ([0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)).
- **An action or a meter is not removed while rows that name it may wait.** The emitter would refuse them.
- **A row that is refused is an alert of the product.** It stays in the table until it is repaired or written off by a person. A relay never drops one in silence.

### What stays

- The writer does not change, and neither does any format.
- The required call stays the rule for an effect that can be undone or repeated.
- `Message` and `SendMessage` stay for a product that wants the message checked inside its transaction.
- A use that arrives more than 72 hours late counts at the time it was recorded, marked `time_adjusted` ([0007](0007-meters.md)).

What this would do to the words of 0034: "The relay never builds a new message" would read "The relay never makes a new id, and never changes what the row says". Its road not taken "A wider window between the id and the record" stands: the window is not wider.

## Consequences

- A product commits its action while the emitter's program is down. The use is recorded when the program is back.
- A late row is refused at the relay, where the product sees it, and no longer accepted and then quarantined.
- **A mistake in an event shows later:** at the relay and not in the transaction. The row is still there to be repaired.
- **The time is the product's word.** It is in effect today, because the id carries the same time.
- `metadata.product.version` names the release that sent the record, and not the one that did the action. The trace id is that of the relay's call, unless the row keeps the first one.

## Roads not taken

- **Keep building in the transaction.** Checked at once, but a paid action then depends on one more running program.
- **Let the relay put its own time in the record,** with the time of the action in a field beside it. The period of a use would follow the wrong one, and the two-minute rule would refuse the id.
- **The writer takes the time from the id.** No new field, but the time of a record would hang on how a product makes its ids.
