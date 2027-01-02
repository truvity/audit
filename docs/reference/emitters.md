# Emitters

The decisions are in [0005](../decisions/0005-the-security-class.md), [0006](../decisions/0006-the-usage-class.md), [0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md), [0004](../decisions/0004-the-record-format.md), [0021](../decisions/0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md) and [0022](../decisions/0022-the-usage-envelope.md). The emitter is a library. There is one in Go and one in Rust. Both write the same bytes, and the shared vectors keep them so ([action table and catalogue](action-table-and-catalogue.md#conformance-vectors)).

**Planned** ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)): the library becomes the inside of `audit-receiver`, and a product holds a thin client of the [emitter block](emitter-block.md)'s contract instead. A program that calls the library today may do so until it moves. This page describes what is built.

## What one call does

A product describes an action once: the action, the outcome, the tenant, the fields and the meters. The emitter:

1. checks that the action is a row of the table, and refuses it if not;
2. fills the attributes that the class requires, from what it knows;
3. replaces each subject with its pseudonym, asking the `seal` block, before the record leaves the process, or takes the [ready pseudonym](#a-ready-pseudonym) that the caller made;
4. adds the note of lost facts, when one is owed ([0005](../decisions/0005-the-security-class.md));
5. validates the record against the schema of its action, and refuses it if it does not validate;
6. builds the canonical bytes (RFC 8785);
7. sets one message id, a UUIDv7, used as `metadata.uid` and as the prefix of each usage event: the caller's, when it gives one ([below](#a-message-id-the-caller-supplies)), and a fresh one made at the time of the call when it does not;
8. builds the usage events, only for an outcome that the meter lists ([0007](../decisions/0007-meters.md)): each is a [usage event](usage-event.md) whose `id` is the message id, a slash and its position among the events built, from 0;
9. hands one message to the transport: the bare record, or the envelope of the record and its usage events ([below](#the-message)).

A browser emitter does not validate. The writer is authoritative.

## The message

The transport port's message is an id and an opaque payload, `Message { id, payload }` (atoom 0.9.0, [atoom record 0025](https://github.com/truvity/atoom/blob/v0.9.0/docs/decisions/0025-generic-blob-transport-and-index.md)). What the payload holds is audit's.

- **The id** is the message id (`metadata.uid`).
- **A message without usage events** has the security record's canonical bytes alone as its payload, a bare record. A bare record is RFC 8785 JSON and begins with `{`. It is byte for byte the payload of a message emitted before the usage part was built.
- **A message with usage events** has a payload in a versioned envelope ([0022](../decisions/0022-the-usage-envelope.md)), which a writer tells apart from a bare record by its first byte without guessing:

| Bytes | Holds |
|---|---|
| 1 | The version, `0x01` |
| 4 | The length of the security record, big-endian |
| that length | The security record |
| 4 | The count of usage events, big-endian: 1 to 64 |
| for each event: 4, then that length | The length of the event, big-endian, then the event ([usage event](usage-event.md)) |

A reader refuses an unknown version, a length of zero or above 16 KiB, a length that runs past the end, a count of zero or above 64, a count that disagrees with the events, and trailing bytes. The Go function `EncodePayload` and the Rust function `encode_payload` make it, and `SplitPayload` and `split_payload` read it; the [usage vectors](../../emitter/README.md#the-vectors) fix its bytes.

## A message id the caller supplies

A call may carry the message id ([0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)): `Event.MessageID` in Go, `Event.message_id` in Rust. It is the id that the writer removes repeats by, so it is what makes a retry safe.

- **A product that retries an operation passes the same id each time** ([when a call ends without an answer](#when-a-call-ends-without-an-answer)). It makes the id once, with `NewUUIDv7` or `new_uuid_v7`, when it builds the message, and keeps it with the operation. For the required call that is when the operation begins. For the outbox it is the action that the message records ([0035](../decisions/0035-the-message-id-is-made-when-the-message-is-built.md); [example](#a-message-id-made-when-the-message-is-built)).
- **The form is a UUIDv7 in the lower-case text form of RFC 9562.** Any other spelling of it, another version and a word of the product's own are refused, so the writer never has to refuse them.
- **The id is made near the time of the record.** The writer quarantines a message whose id and record are more than two minutes apart, in either direction ([writer state](writer-state.md)). The emitter refuses an id that is further from its clock than that, with reason `message_id` and path `message_id.time`, so that the caller learns it at once and not from a quarantine report. A call that builds again more than two minutes after the id was made is refused, unless the event carries [the time of its action](#an-event-that-says-when-it-occurred).
- **A message that was built earlier is sent as it is.** A product that may use an outbox makes the id and builds the whole message at the time of the action, never at an earlier reservation or attempt (`Message` in Go, `message` in Rust, with the caller's id), stores the id and the payload bytes in its outbox row in the same transaction, and a relay sends them later with `SendMessage` (Go) or `send_message` (Rust): blocking, with the stored id, the bytes unchanged ([0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md#the-outbox-is-an-exception-to-the-required-call)). The call checks the frame and the age: a UUIDv7 id, no more than 13 days behind the clock, a payload that is a record or an envelope, a record that validates against its action's schema, `metadata.uid` equal to the id, and the id's time within two minutes of the record's. So the two-minute rule holds, and a relay that sends hours after the action or after a crash is accepted. The writer takes the message as late until its stale window of 14 days ([writer state](writer-state.md)). It counts nothing as lost, and a repeat is the same id and the same bytes, so the writer stores it once.
- **A message more than 13 days old is refused** ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)): `failed_precondition`, reason `too_old`, path `message_id.time`, and nothing is sent. The age is that of the id. The bound is the one of [the time of an action](#an-event-that-says-when-it-occurred), one day inside the writer's window. Exactly 13 days is sent. The relay keeps the row, and a person repairs it. An id ahead of the clock is not refused by this check.
- **The id is checked before anything is asked of the `seal` host,** and a refusal sends nothing.
- **The id is never in the error.** The reason and the path name the rule.

### When a call ends without an answer

This holds after every answer of the kind [`no_answer`](emitter-block.md#what-a-stored-row-does-after-a-refusal), from the emitter block or the library: a deadline that passed or a broken connection, for example.

- **The product does not know whether the record is stored.** The record may be stored later, and its usage with it, for example when the queue was away and comes back.
- **The product sends the same event again, with the same message id.** It makes one id for the operation, before the first send. The writer then counts the operation once ([0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)).
- **The same event has the same time.** The product sets [`occurred_at`](#an-event-that-says-when-it-occurred) with the id and repeats the same content. Without that time, a repeat more than two minutes after the id was made is refused (reason `message_id`, path `message_id.time`).
- **A new id for the retry of the same operation counts it twice** when the first one was stored.
- **An answer without an error to a repeat does not say that the repeat's content is stored.** The writer stores one message of an id: the first that it accepts. It drops every later one without a word and does not compare the content. So one id is never used for two different facts. A row whose content must change gets a new id ([a repair](#a-repair-names-the-message-it-stands-for)).
- **The log may hold an operation that the product gave up.** Its record and its use may be in the log although the operation was not done. A product that must not count such an operation uses an outbox, where [record 0050](../decisions/0050-when-a-product-may-use-an-outbox.md) allows one: the outbox row goes into the transaction of the action, so only an action that was done is sent. A grant, a token signature and the other actions that 0050 names keep the required call, made before the effect. For them the log may hold a use of an operation that was not done ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md#what-the-product-holds)).

### A message id made when the message is built

An example of a product that reserves, makes a long call to a provider, and then uses what the provider returns. The call can take hours, and the use cannot be undone.

1. **Reserve.** The product writes a reservation and gets its own id. It makes no message id and sends nothing.
2. **The provider call** runs for hours.
3. **Use.** The provider's result arrives. In one transaction the product makes a new UUIDv7, builds the message with `Message` (`message` in Rust) and that id, and writes the outbox row with the id and the bytes. The reservation's id goes into the event as `data.request_id`.
4. **The relay** reads the row later and sends the stored bytes, unchanged, with `SendMessage` (`send_message` in Rust).

Had the product used the reservation's id as the message id, the id's time would be hours from the record's time, and the emitter would refuse it (reason `message_id`, path `message_id.time`). The two-minute rule is unchanged.

## A ready pseudonym

A subject carries either its identifier (`Value`, `value`) or a pseudonym that the caller made itself (`Subject.Pseudonym`, `Subject::pseudonym`, `pseudonym` in the [emitter block](emitter-block.md)), never both and never none ([0054](../decisions/0054-a-caller-may-replace-a-persons-identifier-itself.md)). It is for a product that holds a pseudonym key of its own. `kind` stays required, and `tenant` is held to the form of a tenant id as with a value.

- **It is written into the record as it is.** No key host is asked, and an emitter without `Pseudonyms` serves the event. The emitter checks the form and the month, and cannot check that the key is the right one.
- **The form** is `p1.<YYYYMM>.<22 characters of base64url>`, exactly: the 22 characters hold 16 bytes, so the last one is `A`, `Q`, `g` or `w`.
- **The month** is, in UTC, that of the record's time ([`OccurredAt`](#an-event-that-says-when-it-occurred) when set). At the edge of a month there are two minutes of tolerance on both sides: the old month is taken until less than two minutes into the new one, and the new month from two minutes before it. With [`OriginalID`](#a-repair-names-the-message-it-stands-for) the month of the old id's time is taken too, with the same tolerance.
- **`SubjectBestEffort` changes nothing for it.** No Mac can fail, and a pseudonym of the wrong form or month is refused, not left out.

To make one, `PseudonymInput` (`pseudonym_input`) gives the input of the keyed hash: the scope, the tenant, the kind and the identifier, each with its length in bytes as 4 bytes big-endian in front. `FormatPseudonym` (`format_pseudonym`) turns the hash (HMAC-SHA384, or its first 16 bytes) and the month into the form. The scope must be the one of the process that takes the event. The domain label is not in the input: the host of a key binds it into the hash, so a product that hashes with a key of its own binds what its `Mac` bound. [`pseudonym-vectors.json`](../../emitter/vectors/pseudonym-vectors.json) holds examples with a test key, which both emitters pass.

The key is the product's: it destroys it, and audit's list of erased tenants does not reach it. A product chooses one way for each kind of identity and keeps it, because a change breaks the link between a person's old and new records.

## An event that says when it occurred

An event may carry the time at which its action occurred ([0046](../decisions/0046-an-event-may-say-when-it-occurred.md)): `Event.OccurredAt` in Go, `Event.occurred_at` in Rust, `occurred_at` in the [emitter block](emitter-block.md). It is the record's time and the time of its usage events, in whole milliseconds, and the month of a pseudonym. Without it the emitter takes its clock. With it, a product whose effect cannot be undone needs no emitter inside the transaction of its action:

1. **At the action,** in one transaction, the product does its work and writes a plain row: a new UUIDv7, the time, and what happened. For a use that is the customer, the meter and the amount.
2. **Later,** its relay reads the row, builds the event from it alone, and makes one call, `EmitRequired` (`emit_required`) with the row's id and time.
3. **The relay deletes the row** when the call succeeds.

The id and the time are both made at the action, never at an earlier reservation. The emitter refuses, each with `failed_precondition` and nothing sent:

| Refused | Reason | Path |
|---|---|---|
| A time without a message id | `occurred_at` | `message_id` |
| A message id that is not a UUIDv7 in the canonical form | `message_id` | `message_id` |
| A message id more than 120000 ms from the time given | `message_id` | `message_id.time` |
| A time more than 13 days before the emitter's clock | `occurred_at` | `occurred_at.past` |
| A time more than 120000 ms after the emitter's clock | `occurred_at` | `occurred_at.future` |

What the product keeps to:

- **The relay builds from the row alone,** the same for each try: the same id, the same time, the same usage events in the same order. The writer drops a repeat by its id and does not compare the bytes, so the first one that was stored counts. Usage events that a crash split from their record are matched by their place in the message ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)).
- **An action or a meter is not removed while rows that name it may wait.** The emitter would refuse them.
- **A row that is refused is an alert of the product.** It stays in the table until a person repairs it or writes it off. A relay never drops one in silence.

A mistake in an event shows at the relay and not in the transaction. `metadata.product.version` names the release that sent the record, unless the event names the release that did the action, which the row stores ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)). The correlation id is that of the relay's call unless the row keeps the first one and the event names it ([the correlation id](#the-correlation-id)). A use that arrives more than 72 hours late counts at the time it was recorded, marked `time_adjusted` ([0007](../decisions/0007-meters.md)). An effect that can be undone or repeated still uses the required call at the time of the action, and `Message` with `SendMessage` stays for a product that wants the message checked inside its transaction.

### When a product may use an outbox

**Where the action is decides, not whether it can be undone** ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)). An action that is a row of the product's own database may use the outbox, with the outbox row in the same transaction. A grant, an issued credential, a token signature, a PIN release and a read of the log keep the required call, and so does an action that writes nothing there.

| Question | Answer |
|---|---|
| A vendor has done paid work, and the emitter is down. May the result be stored now and the outbox row later? | No. The [plain row](#a-plain-row-in-the-products-transaction) goes into the transaction that stores the result, with the id made there. It needs no emitter. The message is built from the row later. |
| Which signatures keep the required call? | Every signature that somebody outside the product will trust: a token, a credential, a message that carries a credential to its holder. A signature that only the product itself checks is not one of them. |
| Which step of giving access is the grant? | The step after which the access can be used. An invitation that opens nothing yet is a row, and may use the outbox. Its activation is the grant and keeps the required call; its record names who gave the access. A sign-up that must not wait for the log stores the person first and activates the access as a step of its own. |

- **The product's sender checks the age before it sends.** `SendMessage` refuses a message more than 13 days old. The sender stops a little earlier: 13 days less the time for which it holds a row it has taken to send.
- **The order of an upgrade to [`original_id`](#a-repair-names-the-message-it-stands-for):** the writer first, then the process that serves the emitter to a product that is not in Go, then the product. The service has no call that tells its version, so a product allows repairs only after that rollout is complete. A repair without the member would count as a second use.

### A repair names the message it stands for

A row that is more than 13 days old is not sent. A person repairs it: the product builds a new message, with a new id and the time of today, that carries the old id as `original_id` ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)). The event says it in `Event.OriginalID` (Go), `Event.original_id` (Rust) or `original_id` in the [emitter block](emitter-block.md).

- **Where it is written.** As `original_id` of the product object, beside `lost`, and as `data.original_id` of each usage event. An event without usage may carry it; its record then holds it alone.
- **The form.** A UUIDv7 in the canonical form, made in a millisecond before that of the message id. Without a `message_id` from the caller, before the time of the record. The emitter refuses any other value with `failed_precondition`, reason `original_id`, path `original_id` or, for one that is not older, `original_id.time`.
- **Only the emitter writes it.** A product's own object may not have a member of that name, and a table need not declare one.
- **The library checks nothing else.** A reader's rule about a use that is already counted ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)), and the rule that a refused gauge sample is not repaired, are not checks of the emitter.

`original_id` may also name a row whose content a person had to correct: an earlier try may be stored although its answer was lost, so a corrected row never goes out under the same id.

### The release of an event and a caller's count of lost facts

Record 0052. Both are fields of the event, for a process that reports for a product that does not hold the emitter.

- **The release.** `Event.Release` (Go), `Event::release` (Rust), `release` of the contract: the release that did the action, written as `metadata.product.version`. It has the form of the configured release and is refused as it is (`invalid_argument`, path `release`, reason `schema`, or `bound` above 1,024 bytes). Empty, the configured release is used. A host may configure none on purpose (`Config.NoRelease`; `Emitter::new_without_release`), and then every event must carry one. A stored message holds its release, so `SendMessage` needs none. The writer does not compare the release with that of its catalogue ([0043](../decisions/0043-the-writer-does-not-compare-releases.md)); it judges the action and the schema. So a product release with a new action or a new member needs its catalogue at the writer before it starts, and a release without one needs nothing.
- **The caller's count.** `Event.CallerLost`, `Event::caller_lost`, `caller_lost`: every best-effort fact of the tenant that the caller lost, before a call (for example one without a pseudonym that it had to make) or without an answer. A call that the serving process answered is counted by that process, in `lost`. It holds `process` (16 lower-case hex digits), `total` (1 to 2^53 - 1) and `since` (Unix milliseconds, 0 to 2^53 - 1), the bounds of `lost`, and is written as `unmapped.<product>.caller_lost`. A table need not declare it. The four emit calls and `Record` take it; `Message` refuses it (`failed_precondition`, reason `call`, path `caller_lost`), because a stored message is sent later.
- **Repeats and sums.** A repeat sends the same event again, `caller_lost` included, also when the count has grown since. The writer drops a repeat by its id and does not compare the bytes, so the first one stored counts; the grown total goes with the next event. One fact can be in both counts, and may even be stored, for example when the caller's deadline passed while the serving process was sending. So, like [`lost`](#the-three-calls), `caller_lost` can count a fact that is stored, and a reader does not add the two up.
- **The order of an upgrade:** the writer first, then the process that serves the emitter, then the product. A serving process older than a field refuses it as `unknown_field`, and a writer older than `caller_lost` refuses the record that holds it. Going back is the reverse order: the product first, then the serving process, the writer last, because an older writer refuses a record that holds `caller_lost`, or a `lost` that the schema does not name.

### The correlation id

`metadata.correlation_uid` is the id of the call being served, read from the context or the header, unless the event names one: `Event.CorrelationID` (Go), `Event::correlation_id` (Rust), `correlation_id` of the contract. It is 1 to 64 characters of `A-Z`, `a-z`, `0-9`, `_` and `-`. An id that the event names wins over the call's, and one that is not of that form is refused (`invalid_argument`, reason `schema`, path `correlation_id`). An id of the call that is not of the form is dropped, and the record has none.

- **Two records of one action carry the same id:** "asked for" and the later result. A reader then finds a request without a result.
- **Where one request causes several such actions,** the product uses an id of its own for each.
- **A stored row keeps it,** and the relay names it in the event.
- **`request_id` of a usage part is another thing:** quota's operation or reservation id.

### A plain row in the product's transaction

```go
// In the transaction of the action. No emitter is needed here.
now := time.Now().Truncate(time.Millisecond)
_, err := tx.ExecContext(ctx,
	`INSERT INTO use_outbox (id, occurred_at_ms, tenant, customer, meter, amount) VALUES ($1, $2, $3, $4, $5, $6)`,
	emitter.NewUUIDv7(now), now.UnixMilli(), tenant, customer, "example.requests", amount)

// In the relay, later: the event is made from the row and nothing else.
err = e.EmitRequired(ctx, emitter.Event{
	Action: emitter.Action{Name: "example.read", ClassUID: 6003, ActivityID: 99, ActivityName: "Read"},
	Status: emitter.StatusSuccess, Tenant: row.Tenant, Caller: "relay", Operation: "read",
	MessageID: row.ID, OccurredAt: time.UnixMilli(row.OccurredAtMS),
	Usage: &emitter.Usage{CustomerID: row.Customer, ProductID: "example", Uses: []emitter.Use{{Meter: row.Meter, Amount: row.Amount}}},
})
if err == nil {
	// delete the row
}
// Otherwise the row stays: try again later, and alert when the emitter refuses it.
```

A product that is not in Go makes the UUIDv7 with any library of its language.

## The three calls

| Call | Waits? | On failure |
|---|---|---|
| Best effort | No | The failure is counted. It is returned to the caller, who logs it. |
| Required | Until the message is durable in the transport | The call returns an error and the operation fails. This call is used for every usage part. |
| Wait, never fail | Asks for the wait | The answer says the fact was not audited. The caller carries on. |

In code, best effort is `Emit` (Rust `emit`), wait-never-fail is `EmitBlockingBestEffort` (`emit_blocking_best_effort`), and the required call is `EmitRequired` or `EmitBlocking` (`emit_required`, `emit_blocking`). Only the required call carries a usage part, and a message with usage events is always sent with `blocking`, so that it is answered once it is durable. A best-effort or wait-never-fail call whose event carries a usage part is refused (`failed_precondition`, reason `call`, path `usage`): nothing is sent, and nothing is counted as lost, because a usage record is never counted as lost ([0006](../decisions/0006-the-usage-class.md)).

An emit is answered only when the message is durable, whichever call is used.

**`lost` can count a fact that is stored.** The emitter counts a fact as lost when its send failed, and such a message can still arrive. So one fact can be both counted as lost and stored: of the facts that it counts, `lost` is an upper bound ([0005](../decisions/0005-the-security-class.md)). It does not count every loss: a process that stops takes with it a total that no record has carried.

## What it refuses

| Refused | Reason |
|---|---|
| An unknown action | Not a row of the table |
| A record that does not validate (reason `schema`). The path holds only member names that the schema declares under `properties`, positions in lists and `*` for the first name it does not declare, where it ends; it is `record` when it cannot be told | The schema of its action |
| A meter that the action's row does not declare, or a retired one (reason `meter`), or an amount outside plus or minus (2^53 - 1) (reason `bound`) | [0007](../decisions/0007-meters.md) |
| A usage part without uses, or with more than 64; without the customer or the product; with an empty organisation; a customer, organisation or product that is not of its form ([0049](../decisions/0049-the-names-in-a-usage-event-have-one-form.md)); a request id or key that is not an id of 1 to 256 characters of `[A-Za-z0-9._:/+=@~*-]`; or any of them that holds an `@` between two non-empty parts or a pseudonym (`p1.<YYYYMM>.<22 base64url characters>`) anywhere | [usage event](usage-event.md), [0017](../decisions/0017-the-organisation-of-a-usage-record-is-optional.md) |
| A usage part on a best-effort or wait-never-fail call | [0006](../decisions/0006-the-usage-class.md) |
| A message id from the caller that is not a UUIDv7 in the canonical form (`failed_precondition`, reason `message_id`, path `message_id`), or whose time is more than 120000 ms from the time of the record (path `message_id.time`) | [0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) |
| A time of the action without a message id, more than 13 days before the clock or more than 120000 ms after it (reason `occurred_at`) | [0046](../decisions/0046-an-event-may-say-when-it-occurred.md), [above](#an-event-that-says-when-it-occurred) |
| A stored message whose id is more than 13 days before the clock (`SendMessage`; `failed_precondition`, reason `too_old`, path `message_id.time`) | [0050](../decisions/0050-when-a-product-may-use-an-outbox.md) |
| An `original_id` that is not a canonical UUIDv7 (`failed_precondition`, reason `original_id`, path `original_id`) or is not older than the message id (path `original_id.time`) | [0050](../decisions/0050-when-a-product-may-use-an-outbox.md), [above](#a-repair-names-the-message-it-stands-for) |
| A string with the shape of an e-mail address | [0004](../decisions/0004-the-record-format.md) |
| A value of `src_endpoint.name` that is not a name the transport gave, a node, or a constant | An address must never reach a record |
| A verified caller (`VerifiedCaller`, `verified_caller`) that is not a canonical workload name; an unverified caller (`UnverifiedCaller`, `unverified_caller`) beside a verified caller, on a class other than 6003 API Activity, or with the status Success (reason `schema`, path `actor.user.uid`) | [Record format](record-format.md#a-verified-workload-caller), [0038](../decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md), [0039](../decisions/0039-the-receiving-gate-records-the-verified-caller.md) |
| A subject with both a value and a pseudonym, or with neither (reason `schema`, path `subject`) | [A ready pseudonym](#a-ready-pseudonym) |
| A ready pseudonym that is not of the form, or of another month than the record's time allows (reason `schema`, path `subject.pseudonym`) | [above](#a-ready-pseudonym) |
| The `lost` field in an event from a caller | Only the emitter writes it |
| A member `original_id` or `caller_lost` in the product object of an event from a caller (reason `schema`) | Only the emitter writes it |
| A release of an event that is not a semantic version (reason `schema`, or `bound`, path `release`), or none where the emitter has none of its own | The release of a record must be one |
| A correlation id that the event names and that is not 1 to 64 of `A-Z`, `a-z`, `0-9`, `_`, `-` (reason `schema`, path `correlation_id`) | [above](#the-correlation-id) |
| A caller's count outside its bounds (reason `schema` or `bound`, path `caller_lost.process`, `.total` or `.since`), or in `Message` (`failed_precondition`, reason `call`, path `caller_lost`) | [above](#the-release-of-an-event-and-a-callers-count-of-lost-facts) |
| At start, a release that is not a semantic version (`MAJOR.MINOR.PATCH` with an optional prerelease and build, no `v`; `0.0.0-dev` is one) (reason `schema`, path `release`) | The writer quarantines a record whose release is not one |
| At start, a product that no project can be named: not 1 to 64 of `a-z`, `0-9`, `.`, `_`, `-`, starting with a letter or digit (reason `schema`, path `product`) | `metadata.product.name` must be the writer's project |
| At start, a scope that no log can have: not 1 to 64 letters, digits, `.`, `_`, `-`, starting with a letter or digit (reason `schema`, path `scope`) | `metadata.log_name` must be the writer's scope |
| At start, a [sender name](#the-sender-name) above 255 bytes (reason `bound`, path `component`) | No transport driver takes a longer one, and the actor must be the sender name |
| When the table is made (`NewTable`, `Table::new`, and so the table file loader), an action name that is not two or more lower-case words joined by dots, with a hyphen only inside a word | No catalogue can hold it, and the writer quarantines a record whose action its catalogue does not name |
| At the call, a tenant that is not a tenant id: not 1 to 128 of `a-z`, `0-9`, `.`, `_`, `-`, or one of `.`, `..`, `-`; empty is the operator's own tenant (reason `schema`, path `tenant`, or `subject.tenant` for the tenant of a subject) | The writer quarantines a record whose `metadata.tenant_uid` is not a tenant id, and the seal host makes no pseudonym key under another name |

The refusals of the last six rows are `invalid_argument` (the table's is an error of `NewTable` or `Table::new`, with the number of the row). The message says the right form, and no refusal holds the value.

- **A best-effort fact that is refused for its tenant is lost** like any other, and is counted in the operator's own total, since no record can name that word.
- **`SendMessage` (`send_message`) does not check the tenant** of a stored message, so that an outbox that holds older rows can be emptied. The writer still decides what it takes.

## Bounds

| What | Bound |
|---|---|
| Record | 16 KiB |
| Usage event | 16 KiB |
| Usage events in one message | 64 |
| Free text | 1,024 characters |
| Sender name | 255 bytes |
| Pseudonym | `p1.<YYYYMM>.<22 characters of base64url>` |
| Tenants with a note of lost facts | 256 per emitter |
| Id time | The id's time is the later of the clock and the last id's time, so ids made by one process increase. After a clock spike the kit follows the clock again when the last id is more than a minute ahead of it. |
| Time sent | Within 14 days behind and one hour ahead of the writer's clock, or the writer quarantines it |

## What it exposes

- **The total of lost facts,** over all tenants, so that a component can export it as a metric ([telemetry](telemetry-and-alerts.md)).
- **A warning** when a record that carries a note is delivered: the process, the total and the time of the first, naming no tenant.

## The transport it uses

The emitter talks to atoom's [transport port](https://github.com/truvity/atoom/blob/master/transport/docs/transport-port.md) as the emitter side: it sends `Emit`, and the driver names the emitter from the platform identity and never from a field of the message.

## The sender name

The name a transport driver gives an emitter is `<component>@<scope>`, from the same two values as the emitter's configuration. It is also the actor of the emitter's records (`actor.user.uid`), and the writer refuses a record whose actor is another name than the sender's (but for a [verified caller](record-format.md#a-verified-workload-caller)). A host passes the function's result to its driver and never writes the name by hand: `SenderName(component, scope)` or `Emitter.SenderName()` in Go, `sender_name(component, scope)` or `Emitter::sender_name` in Rust. The emitter does not compare the name with the transport.

## Check a name before you send it

A product checks a name of a usage event with the emitter library, for example when a person types it, and keeps no copy of the pattern. Each function answers true or false, and is the check that the emitter itself makes.

| Name | Go | Rust |
|---|---|---|
| `customer_id`, and `organization_id` too | `ValidCustomerID` | `valid_customer_id` |
| `product_id` | `ValidProductID` | `valid_product_id` |
| A meter's name | `ValidMeter` | `valid_meter` |
| A meter's unit | `ValidUnit` | `valid_unit` |

The forms are those of [0049](../decisions/0049-the-names-in-a-usage-event-have-one-form.md), tested with [`usage-names.json`](../../emitter/vectors/usage-names.json). A true answer is about the form alone: the emitter still refuses a meter that the action's row does not declare. An absent `organization_id` is left out, not sent empty.

## Test your messages in CI

The emitter cannot know what the writer knows: the published catalogue and meters, and the sender name that your transport driver gives. So test both in the product's own CI, in any language, with [`audit-writer try`](../../writer/README.md#audit-writer-try), which judges by the writer's own checks and stores nothing.

1. Take the configuration documents that your writer reads: `audit-log.json`, `audit-catalogue.json` and, with usage, `meter.json`.
2. In the test, emit one message of each action through **the transport driver that you deploy, with its settings**, receive it on the consumer side of the transport port, and write each delivery as one line of JSON. Do not type the sender name: a name written by hand proves nothing about the driver.
3. Run `audit-writer try` over those lines. Any exit status but 0 fails the job, an empty input included.

It does not check repeats, the sealing, the queue or the settings of your deployed driver.

## Built and planned

Built: the Go and Rust emitters in this repository ([`emitter/`](../../emitter/README.md)), with the three calls, the checks, the note and the shared vectors, configured by each product with its name, scope, component, action table and `Mac`; the product object is `unmapped.<product>` for every product. Built in both, in step 2 of [the plan](../plan.md): the usage part, the envelope and the meters of a row. The writer's side of the usage part is built too ([usage event](usage-event.md#what-the-writer-checks)).

Built in both, and in the emitter block: [an event that says when it occurred](#an-event-that-says-when-it-occurred). The writer and the formats did not change for it.

Built in both, and in the emitter block: the refusal of a message more than 13 days old and [`original_id`](#a-repair-names-the-message-it-stands-for); the writer takes the member ([record format](record-format.md#the-emitters-fields)).

Built in both, and in the emitter block: [the release of an event and a caller's count](#the-release-of-an-event-and-a-callers-count-of-lost-facts), and the [kinds of a refusal](emitter-block.md#what-a-stored-row-does-after-a-refusal); the writer takes `caller_lost`. Planned: the `audit-receiver` of record 0052.
