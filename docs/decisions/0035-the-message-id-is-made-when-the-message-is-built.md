# 0035. The message id is made when the message is built

Status: accepted, 2026-12-10 (the owner's decision, 2026-12-10). Partly supersedes [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md): the bullet that says when the product makes the id. Partly superseded by [0046](0046-an-event-may-say-when-it-occurred.md): the id is made when the message is built.

## Context

[0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) says "The product makes the id once, when the operation begins, and keeps it with the operation". A product with a long provider call, one that can take hours, read that as the step that reserves, before the call, and planned to use the reservation's id as the message id.

That fails. The record's time is the time of the action, hours after the reservation. The emitter refuses an id whose time is more than two minutes from the record's, and the writer quarantines such a message ([0008](0008-the-log.md)). The words "when the operation begins" were right for the required call and wrong for the outbox. What was meant is the moment the message is built.

## Decision

- **The product makes the id once, when it builds the message, and keeps it with the operation.**
  - **The required call:** that is when the operation begins. A retry within two minutes passes the same id.
  - **The outbox:** that is the action that the message records, for example the use step when a provider's result arrives, in the same transaction that writes the outbox row. It is never an earlier reservation or attempt.
- **An earlier reservation or attempt id may travel inside the event** as `data.request_id` ([usage event](../reference/usage-event.md)). It is not the message id.
- **The rest of [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) stands:** the form of the id, the two-minute rule between the id and the record, `SendMessage` for a message built earlier, and the writer's 14 days.

## Consequences

- No behaviour changes. The emitter, the writer and the two-minute rule are as they were. This record makes the words exact, so that nobody reuses an id that was made before a long external call.
- [emitters](../reference/emitters.md#a-message-id-made-when-the-message-is-built) has a worked example.

## Roads not taken

- **A wider window between the id and the record.** [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) rejected it: a relay that sends the bytes built at the time of the action needs none, so the writer's rule stays.
