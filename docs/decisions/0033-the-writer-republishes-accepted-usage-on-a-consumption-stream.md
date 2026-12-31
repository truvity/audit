# 0033. The writer republishes accepted usage on a consumption stream

Status: accepted, 2026-12-10 (the owner's decision, 2026-12-10). Partly supersedes [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md): when a consumption stream is configured, the acknowledgement of a message with usage comes after its events are published. Partly superseded by [0044](0044-the-consumption-stream-goes-when-the-reader-gives-usage-totals.md): the stream goes in the release after the one that has the reader's usage totals; until then this record stands in full.

## Context

[0006](0006-the-usage-class.md) says that billing and limits read a stream made for them and never parse security records. No such stream exists. The usage log is sealed under the tenant's evidence key ([0011](0011-evidence-encryption-and-pseudonyms.md)), has no index and has no reader yet, so nothing can add up use while it happens. A product that bills needs running totals within seconds, and a way to check them against the evidence. Quota counters are not consumers of such totals: they are approximate, admit only, and reset each period ([0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)).

A consumer could read the audit stream (`<ns>.audit.<product>`) and add up the usage parts. It would count what the writer refused, quarantined or voided ([0030](0030-a-held-usage-event-whose-message-is-refused-is-voided.md)), and it would hold the security records it must never parse.

The writer is the one place that knows which usage events are accepted: the ones whose message it stored. It already holds each event in clear when it validates it ([0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)), and the event already crossed the transport in clear.

## Decision

### The stream

- **After the writer stores a message with usage events, it republishes each event, in clear, on a stream of its own.** The subject is `<ns>.usage.<product>`, as the audit subject is `<ns>.audit.<product>`. The stream, its name, its retention and who may publish and read are the deployment's.
- **The message is atoom's transport message.** Its `id` is the event's id, `<message id>/<n>`, and its payload is the usage event exactly as the emitter built it ([usage event](../reference/usage-event.md)): opaque ids, the meter, the unit, the amount, the time. Nothing is added, and nothing is left out. atoom's NATS driver sets the header `Nats-Msg-Id` to the message id, so the stream drops a repeat inside its duplicate window.
- **Only accepted usage is published.** A message that the writer refuses or quarantines publishes nothing. A held event whose message is refused when it comes again is voided ([0030](0030-a-held-usage-event-whose-message-is-refused-is-voided.md)) and is never published. A consumer of the stream subtracts no void.
- **The stream is off by default.** A writer publishes only when its deployment names a stream, and then the `AuditLog` must declare a usage log. A writer without one behaves as before.

### Order and crash safety

- **The order of a batch is that of [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md), then the publication, then the acknowledgement:** the usage log, the audit log, one put of the state, the checkpoints, the events of the batch to the stream, and only then the acknowledgement. The writer does not acknowledge a message whose events the stream has not taken.
- **The writer's state holds the ids of the stored messages whose events are not yet known to be published** (`usage_to_publish`). The put that stores a batch adds the ids of its messages that carry usage events. A later put drops the ids that this process has published.
- **A crash between the put and the acknowledgement loses nothing.** The transport delivers the messages again. A repeat is normally dropped. A repeat whose id is in `usage_to_publish` is not: the writer publishes its events again, then acknowledges it. The events come from the message, because the log holds them only sealed and the writer has no `Open` ([0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md)).
- **The ids a restart leaves in the list are harmless.** They belong to messages that were published and acknowledged. They leave the list with the window of the hot ids, and if their message ever came again, its events would be published a second time.
- **A stream that does not take an event stops the acknowledgement.** The batch is given back and delivered again, and the audit stream's backlog grows for as long as it lasts. This couples audit's progress to the availability of the consumption stream. **Open:** whether a deployment wants a bounded wait, after which the writer acknowledges and counts the events it did not publish. That would make the consumption stream a hint for billing, which no counter corrects from.

### What consumers may rely on

- **Delivery is at least once.** A consumer is idempotent by the event's `source` and `id`, and keeps that memory for as long as it keeps a total. The stream's duplicate window is a convenience of minutes.
- **There is no order across messages.** The events of one message are published in their order. A consumer that needs an order uses the `time` of the events.
- **The retention is the stream's.** A consumer that is down for longer than that loses those events; a billing consumer takes its totals from the reader export. Nothing rebuilds a counter.
- **The stream is never invoice truth.** The sealed usage log is, read through the reader's export with the voided events subtracted ([0006](0006-the-usage-class.md), [0007](0007-meters.md)). A consumer's totals may differ from it: a late event, a consumer that was down, a bug. A product that bills takes its invoice from the export, and the export wins.
- **The consumers are billing exports and a product's own totals.** Quota counters do not consume the stream ([0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)). audit builds none of the consumers.

### What it carries and for how long

The stream carries what the audit stream already carries: usage events with opaque ids and no personal data ([0006](0006-the-usage-class.md), [0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md)). It holds no evidence key. It does not keep an event longer than its own retention, which the deployment declares and which has no default here, as for a log ([0019](0019-floors-are-a-declared-switch.md)).

### Built and planned

Built: the writer's publication behind `--usage-nats-stream` and `--usage-nats-subject`, or `--usage-socket`; the state field `usage_to_publish`; and their tests, on the spool's semantics and on JetStream. The requirement rows `REQ-AUDIT-273` to `REQ-AUDIT-276` carry the rules. Planned: the deployment's stream, and the first consumer, in truvity/quota.

## Consequences

- A billing export reads accepted usage within seconds of the batch, and never sees what the writer refused.
- A deployment makes one more stream, gives the writer the right to publish to it, and chooses its retention.
- A batch with usage takes a little longer, by one publish for each message.
- The writer's state has one more optional field. A state without it reads as before.
- The writer's acknowledgement depends on the consumption stream when it is on.
- A billing consumer must be idempotent and takes its invoice from the reader export. Quota counters do not consume the stream. The stream makes counting easy and does not make it exact.

## Roads not taken

- **Consumers read the audit stream.** They would count what the writer refused, quarantined and voided, and they would hold security records.
- **The emitter publishes a second message to a usage subject.** A dual write, which [0006](0006-the-usage-class.md) rejected: either message could arrive alone.
- **Publish before the put of the state.** A consumer would count events that the log then did not take.
- **A cursor into the usage log, and a replay from it after a crash.** The events there are sealed, and the writer does not hold the key to open them. The only clear copy after a crash is the message that the transport delivers again, so the writer keeps the ids that still owe a publication, and not a position.
- **Publish after the acknowledgement, from memory.** A crash loses events with no trace, and the consumer's totals are short for good.
- **A queue of clear events in the bucket.** It would put amounts and customer ids in clear in the evidence bucket, outside the evidence key.
- **A consumer that reads the sealed usage log.** Every read opens every entry under the tenant's evidence key, and no reader exists yet ([plan](../plan.md), step 3).
