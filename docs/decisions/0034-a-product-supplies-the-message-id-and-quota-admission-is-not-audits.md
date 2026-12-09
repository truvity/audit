# 0034. A product may supply the message id, and quota admission is not audit's

Status: accepted, 2026-12-10 (the owner's decision, 2026-12-10). Partly supersedes [0001](0001-purpose-scope-and-neighbours.md) and [0006](0006-the-usage-class.md).

## Context

Products that sell by use must refuse over-use before they act, and they must count it afterwards. Three words of the first set do not fit that any more.

- [0001](0001-purpose-scope-and-neighbours.md) says audit is not a limit check, and that "sluis runs one on its own counters". [0006](0006-the-usage-class.md) says that sluis compares a counter per customer, organisation and product with a limit that the product writes, on the request path. Since then sluis has moved its counter key to the customer and the product, or the tenant and the client, and product APIs take the group's identity provider's tokens and never a sluis token ([sluis 0048](https://github.com/truvity/sluis/blob/main/docs/decisions/0048-product-apis-take-the-identity-providers-tokens.md), [0053](https://github.com/truvity/sluis/blob/main/docs/decisions/0053-the-limit-counter-is-keyed-by-customer-and-product-and-sluis-never-uses-the-organisation.md)). sluis is not on a product's request path, so it cannot admit a product's paid action.
- [0006](0006-the-usage-class.md) promises that "a retry after an uncertain answer neither loses nor doubles a record". The emitter makes a fresh UUIDv7 for each call and does not retry. A product that retries an operation after a timeout sends a new message, and the writer stores both. The promise holds for a transport that delivers a message again, and not for a retry by the product.
- [0006](0006-the-usage-class.md) requires the call: the operation fails when the transport does not accept the record. For an effect that cannot be undone, such as a charge, a paid call to a vendor or a message that was sent, the call can only say "failed" after the effect has happened.

## Decision

### Quota admission is not audit's

- **audit admits nothing and refuses nothing.** It holds no limit, counter, plan, price or balance. What [0001](0001-purpose-scope-and-neighbours.md) says audit is not, it still is not.
- **A product's quota admission is truvity/quota's.** It is a sibling repository, a library on atoom's `state` block that a product runs in its own project's store. Its design is its own.
- **sluis checks only its own operations,** with counters of its own. It does not admit the paid actions of products. This overtakes the words of [0001](0001-purpose-scope-and-neighbours.md) that say sluis "keeps the limit check", and the paragraph of [0006](0006-the-usage-class.md), "The limit check stays with the product that runs it", which names sluis's counters for products.
- **A refusal by a limit is never metered use,** as before ([0007](0007-meters.md)).
- **The usage log stays the evidence of use,** and the source of truth for invoices. A counter, wherever it lives, is the source of admission now and never of money. The consumption stream ([0033](0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)) is how counters learn what was accepted.

### The message id may be the caller's

- **A call may carry the message id.** It must be a UUIDv7 in the lower-case form of RFC 9562. The emitter refuses another form with `failed_precondition` and the reason `message_id`. Without one, it makes a fresh UUIDv7 as before.
- **A product that retries an operation passes the id of the first attempt.** The writer removes a repeat by that id, so the fact is stored once. This makes the promise of [0006](0006-the-usage-class.md) true for a retry by the product. The product makes the id once, when the operation begins, and keeps it with the operation.
- **The id's time must be near the record's.** The writer quarantines a message whose id and record are more than two minutes apart ([0008](0008-the-log.md); [writer state](../reference/writer-state.md)), and the quarantine tells the product nothing. The emitter therefore refuses an id more than two minutes from its own clock (reason `message_id`, path `message_id.time`), where the caller sees it. A retry later than that cannot reuse the id.
- **Open:** whether the writer should take a wider window for an id that the caller chose, so that a retry after a longer outage can reuse it. That changes the writer's rule for time ([0008](0008-the-log.md)) and is not decided here. Until it is, the window is the writer's, two minutes.
- **The id is not secret and not personal data.** It is the record's `metadata.uid`.

### The outbox is an exception to the required call

- **The required call stays the rule** for a product whose effect can be undone or repeated. It records the use before the effect, and the operation fails when the record is not accepted ([0006](0006-the-usage-class.md)).
- **A product whose effect cannot be undone records the action and an outbox row in one transaction, and emits afterwards with the fixed id.** The row holds the message that the emitter built when the action was done (`Message`): its id and its payload, whose time is the time of the action. A relay sends that payload to the transport and waits for it to be durable, as often as it takes, with the same id.
- **A usage record is still never dropped and never held in memory.** The outbox row is durable in the product's store, in the transaction of the action, before the operation answers. The writer stores a repeat once, so a relay that sends twice does no harm.
- **The relay never builds a new message.** A new id or a new payload is a new fact. The time of use of the message is the time of the action, within the 72 hours of [0007](0007-meters.md).
- **An outbox that does not drain is an alert of the product.** audit counts nothing for it.
- **Only the emitter library builds a usage part,** as before: the row holds what `Message` returned. The library has no call that sends a stored message yet, so a relay sends `Message{id, payload}` to the transport port itself. **Open:** whether the library should offer that call.

## Consequences

- audit stays small and public, with no hot path of a product in it. The admission is built where the counter lives.
- A retry by a product stores one fact, within two minutes of the id's making. Beyond it, the product must use the outbox, or the open question above must be decided.
- A product whose effect cannot be undone can record the use after it, without ever losing it.
- sluis's roadmap row for a limit check of products is not audit's to carry, and sluis re-cuts it for its own operations.
- A usage fact has one more way to arrive late: the relay's delay, bounded by [0007](0007-meters.md)'s 72 hours.

## Roads not taken

- **The limit check in audit's emitter.** audit, public and a library in every product, would own a hot path and a state, and "record" and "admit" would be one failure.
- **sluis as the shared check.** Products do not pass through sluis, so a product's action would call across projects, and writing limits needs a caller identity that does not exist.
- **A new id for each attempt, with the product deduplicating.** Every product would build the dedup that the writer already has.
- **A longer id window now.** It changes the writer's time rule in a record about the emitter. It waits for its own record.
- **The outbox for every call.** A stateless product has no database to hold a row, and the required call is simpler and as safe where the effect can be repeated.
- **No exception: fail the operation when the record is not accepted, for every effect.** A charge that happened would be reported as failed, and the customer would retry and pay again.
