# 0034. A product may supply the message id, and quota admission is not audit's

Status: accepted, 2026-12-10 (the owner's decision, 2026-12-10). Partly supersedes [0001](0001-purpose-scope-and-neighbours.md) and [0006](0006-the-usage-class.md). Partly superseded by [0035](0035-the-message-id-is-made-when-the-message-is-built.md): the id is made when the message is built, not at an earlier step of the operation. Amended 2026-12-11 (owner decision): sluis has no quota limits, so the bullet "sluis checks only its own operations" and the line on sluis's roadmap row are withdrawn (see the note under that bullet). Partly superseded by [0046](0046-an-event-may-say-when-it-occurred.md): the outbox holds the built message, and the relay never builds one. Partly superseded by [0050](0050-when-a-product-may-use-an-outbox.md): when a product may use an outbox, and that `SendMessage` refuses a message more than 13 days old. Partly superseded by [0052](0052-audit-receiver-the-service-every-product-reports-to.md): a call to the receiver that carries usage must carry the message id.

## Context

Products that sell by use must refuse over-use before they act, and they must count it afterwards. Three words of the first set do not fit that any more.

- [0001](0001-purpose-scope-and-neighbours.md) says audit is not a limit check, and that "sluis runs one on its own counters". [0006](0006-the-usage-class.md) says that sluis compares a counter per customer, organisation and product with a limit that the product writes, on the request path. Since then sluis has moved its counter key to the customer and the product, or the tenant and the client, and product APIs take the group's identity provider's tokens and never a sluis token ([sluis 0048](https://github.com/truvity/sluis/blob/main/docs/decisions/0048-product-apis-take-the-identity-providers-tokens.md), [0053](https://github.com/truvity/sluis/blob/main/docs/decisions/0053-the-limit-counter-is-keyed-by-customer-and-product-and-sluis-never-uses-the-organisation.md)). sluis is not on a product's request path, so it cannot admit a product's paid action.
- [0006](0006-the-usage-class.md) promises that "a retry after an uncertain answer neither loses nor doubles a record". The emitter makes a fresh UUIDv7 for each call and does not retry. A product that retries an operation after a timeout sends a new message, and the writer stores both. The promise holds for a transport that delivers a message again, and not for a retry by the product.
- [0006](0006-the-usage-class.md) requires the call: the operation fails when the transport does not accept the record. For an effect that cannot be undone, such as a charge, a paid call to a vendor or a message that was sent, the call can only say "failed" after the effect has happened.

## Decision

### Quota admission is not audit's

- **audit admits nothing and refuses nothing.** It holds no limit, counter, plan, price or balance. What [0001](0001-purpose-scope-and-neighbours.md) says audit is not, it still is not.
- **A product's quota admission is truvity/quota's.** It is a sibling repository, a library over atoom's store port that a product runs in its own project's store. Its counters count its own admissions: they never read the usage log or the consumption stream. Its design is its own.
- **sluis checks only its own operations,** with counters of its own. It does not admit the paid actions of products. This overtakes the words of [0001](0001-purpose-scope-and-neighbours.md) that say sluis "keeps the limit check", and the paragraph of [0006](0006-the-usage-class.md), "The limit check stays with the product that runs it", which names sluis's counters for products.

  Note (2026-12-11): withdrawn, together with the line under Consequences about sluis re-cutting its roadmap row for its own operations. The accepted text is kept. sluis has no quota limits: its operations are held back by rate limits (Cloudflare's WAF at the edge, then entry's token buckets) and policy caps on mints, never by a count of use per customer or product ([sluis 0067](https://github.com/truvity/sluis/blob/main/docs/decisions/0067-sluis-has-no-quota-limits-its-operations-are-held-back-by-rate-limits-and-policy-caps-only-and-a-product-checks-its-own-quota.md)). A product checks its own quota. What this record decides about the message id, and that a product's admission is not audit's, stands.
- **A refusal by a limit is never metered use,** as before ([0007](0007-meters.md)).
- **The usage log stays the evidence of use,** and the source of truth for invoices. A quota counter, wherever it lives, is approximate, admits only and resets each period. It is never the source of money, it never reads the consumption stream and nothing corrects it: there is no reconciler. Invoices come from the sealed usage log through the reader export, or from a product's own ledger. The consumption stream ([0033](0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)) is how billing exports learn what was accepted; quota counters never read it.

### The message id may be the caller's

- **A call may carry the message id.** It must be a UUIDv7 in the lower-case form of RFC 9562. The emitter refuses another form with `failed_precondition` and the reason `message_id`. Without one, it makes a fresh UUIDv7 as before.
- **A product that retries an operation passes the id of the first attempt.** The writer removes a repeat by that id, so the fact is stored once. This makes the promise of [0006](0006-the-usage-class.md) true for a retry by the product. The product makes the id once, when the operation begins, and keeps it with the operation.
- **The id's time must be near the record's.** The writer quarantines a message whose id and record are more than two minutes apart ([0008](0008-the-log.md); [writer state](../reference/writer-state.md)), and the quarantine tells the product nothing. A call that builds a message takes the clock for the record's time, so the emitter refuses an id more than two minutes from its own clock (reason `message_id`, path `message_id.time`), where the caller sees it. The rule is between the id and the record, and not between either and the time of delivery: a message that was built at the time of the action and is sent later keeps both times, and passes (see the outbox below).
- **A retry that builds again is bound by the two minutes.** A call that is repeated with the old id after more than two minutes builds a new record, with a new time, and the emitter refuses it. A product that must retry later sends the message that it built the first time and stored (`SendMessage` in Go, `send_message` in Rust), and does not build it again. The writer's rule did not change.
- **The id is not secret and not personal data.** It is the record's `metadata.uid`. Its time is also the time from which truvity/quota takes the period of a quota counter; that rule is quota's, and audit only keeps the id's time honest.

Note (2026-12-11): that holds for a short action. For an outbox action the period is taken from the operation id that the product gives quota, which travels in the event as `data.request_id` ([0035](0035-the-message-id-is-made-when-the-message-is-built.md)); the message id's time is then the time of the action.

### The outbox is an exception to the required call

- **The required call stays the rule** for a product whose effect can be undone or repeated. It records the use before the effect, and the operation fails when the record is not accepted ([0006](0006-the-usage-class.md)).
- **A product whose effect cannot be undone records the action and an outbox row in one transaction, and emits afterwards with the fixed id.** At the time of the action the product builds the whole message with the emitter (`Message` in Go, `message` in Rust, with the caller's id in the event). The record's time is the time of the action and its `metadata.uid` is the caller's id, so the two are together. The product stores the id and the payload bytes in the outbox row, in the transaction of the action.
- **The relay sends the stored bytes, unchanged, with the same id.** It calls `SendMessage` (Go) or `send_message` (Rust), which waits for the transport to hold the message durably, as often as it takes, minutes or hours after the action and after a crash. The call checks the frame (a UUIDv7 id, a payload that is a record or an envelope, a record that validates against its action's schema, the record's `metadata.uid` equal to the id, the id's time within two minutes of the record's) and never the clock, so a message built an hour earlier is accepted by the emitter and keeps its id. It counts nothing as lost, because the row is the copy.
- **The writer sees an id whose time is the record's time,** so the two-minute rule passes, and the message is late and not wrong. The real bound is the writer's stale window: a message whose record time or id time is more than 14 days behind the writer's clock is quarantined as `stale` ([0008](0008-the-log.md)), and the writer remembers ids for the same 14 days. The relay must therefore drain a row within 14 days of the action, with a margin; an outbox row older than that is the product's alert. The writer stores a repeat once inside the window, so a relay that sends twice does no harm.
- **A usage record is still never dropped and never held in memory.** The outbox row is durable in the product's store, in the transaction of the action, before the operation answers.
- **The relay never builds a new message.** A new id or a new payload is a new fact. A usage event counts at its time of use when that is within 72 hours of the time the writer recorded it, and otherwise at the recorded time, marked `time_adjusted` ([0007](0007-meters.md)), so a relay that drains after more than 72 hours moves the fact in time and does not lose it.
- **An outbox that does not drain is an alert of the product.** audit counts nothing for it.
- **Only the emitter library builds a usage part,** as before: the row holds what `Message` returned, and `SendMessage` sends it.

## Consequences

- audit stays small and public, with no hot path of a product in it. The admission is built where the counter lives.
- A retry by a product that builds again stores one fact, within two minutes of the id's making. A retry that sends the stored message stores one fact for as long as the writer's window, 14 days.
- A product whose effect cannot be undone can record the use after it, without ever losing it.
- sluis's roadmap row for a limit check of products is not audit's to carry, and sluis re-cuts it for its own operations.
- A usage fact has one more way to arrive late: the relay's delay. It is taken until the writer's stale window of 14 days, and counted at its recorded time after the 72 hours of [0007](0007-meters.md).
- The emitter libraries have one more call, `SendMessage` and `send_message`, so a product does not send the transport port a message by hand.

## Roads not taken

- **The limit check in audit's emitter.** audit, public and a library in every product, would own a hot path and a state, and "record" and "admit" would be one failure.
- **sluis as the shared check.** Products do not pass through sluis, so a product's action would call across projects, and writing limits needs a caller identity that does not exist.
- **A new id for each attempt, with the product deduplicating.** Every product would build the dedup that the writer already has.
- **A wider window between the id and the record in the writer.** A relay that sends the bytes built at the time of the action needs none, so the writer's rule stays.
- **A reconciler that corrects quota counters from the consumption stream or the sealed log.** A counter would turn into a second ledger. The owner chose approximate, admission-only counters that reset each period; money is read from the sealed usage log.
- **The outbox for every call.** A stateless product has no database to hold a row, and the required call is simpler and as safe where the effect can be repeated.
- **No exception: fail the operation when the record is not accepted, for every effect.** A charge that happened would be reported as failed, and the customer would retry and pay again.
