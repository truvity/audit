# Usage event

This page lists the attributes of a usage record and the rules of its time.

The decisions are in [0006](../decisions/0006-the-usage-class.md), [0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md), [0017](../decisions/0017-the-organisation-of-a-usage-record-is-optional.md), [0021](../decisions/0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md), [0022](../decisions/0022-the-usage-envelope.md) and [0007](../decisions/0007-meters.md). A usage event is a [CloudEvents](https://github.com/cloudevents/spec/blob/v1.0.2/cloudevents/spec.md) 1.0 event (1.0.2) in structured mode, as JSON in RFC 8785 form. Its shape follows OpenMeter's usage events: the `type` selects a meter, the `subject` is the aggregation key, and `data` holds the unit, an amount and the request id.

## Attributes

| Attribute | Value |
|---|---|
| `specversion` | `1.0` |
| `id` | `<message id>/<n>`: the security record's `metadata.uid` (UUIDv7) and the event's position in the usage part, from 0 |
| `source` | The emitter: the component's name alone, as in `Config` ([0022](../decisions/0022-the-usage-envelope.md)) |
| `type` | The meter, named by its `Meter` document: a lower-case letter, then at most 63 of `a-z`, `0-9`, `_`, `.` and `-` |
| `subject` | The aggregation key: the tenant, or a key of the product's own within the tenant. Never personal data. The tenant unless the product gives a key, and absent when the event has neither ([0022](../decisions/0022-the-usage-envelope.md)). |
| `time` | The time of use: the record's `time`, as RFC 3339 in UTC with milliseconds (`2026-11-04T00:00:00.123Z`) |
| `datacontenttype` | `application/json` |
| `data` | See below |

### `data`

| Member | Holds |
|---|---|
| `unit` | The meter's unit: a lower-case letter, then at most 31 of `a-z`, `0-9` and `_` |
| `amount` | A signed integer within plus or minus (2^53 - 1), for a count and a gauge alike ([0022](../decisions/0022-the-usage-envelope.md)). A count adds up. A gauge is an absolute sample. |
| `request_id` | Carries the operation id given to quota `Admit`, or a reservation id, when it differs from the message id ([0035](../decisions/0035-the-message-id-is-made-when-the-message-is-built.md)). |
| `customer_id` | The customer: who pays the product for the use. **Required.** An opaque id, never personal data: 1 to 128 characters of `[A-Za-z0-9._:+=@~*-]` |
| `product_id` | The product. **Required.** A lower-case letter, then at most 62 of `a-z`, `0-9` and `-` |
| `organization_id` | The organisation. **Optional.** An opaque id in the form of `customer_id`. Carried when the emitting product knows the organisation, and left out otherwise. |
| `original_id` | **Optional, on a repair only.** The message id of the row that was refused as too old, or whose content a person had to correct: a canonical UUIDv7 made before the message id of the event. The emitter writes it on each usage event of the message ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md), [emitters](emitters.md#a-repair-names-the-message-it-stands-for)). |

The member names are fixed by [0021](../decisions/0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md): `_id` like `request_id`, and the US spelling of OCSF, CloudEvents and OpenMeter in the name, while the prose says "organisation".

A usage event has no pseudonym, subject, e-mail address or free text.

### The identifiers

The forms are those of [0049](../decisions/0049-the-names-in-a-usage-event-have-one-form.md). The file [`emitter/vectors/usage-names.json`](../../emitter/vectors/usage-names.json) holds values that each form accepts and refuses, and the emitters, the writer and the configuration loader are tested with it.

**`customer_id` is not the company that an installation is made for.** One installation serves one such company, and its logs may name thousands of customers.

| Case | The writer |
|---|---|
| `customer_id` or `product_id` is missing | Refuses the event, and its whole message with it |
| `organization_id` is missing | Accepts the event |
| `organization_id` is present and empty | Refuses the event |

An emitter that has no organisation leaves the member out. It sends no empty value and no placeholder. The member is optional ([0017](../decisions/0017-the-organisation-of-a-usage-record-is-optional.md)).

**A consumer expects the customer and the product on every event, and the organisation on some.** A report by organisation covers the events that carry one. It does not count the others as an organisation of their own, and a total per customer and product still includes them.

## The idempotency key

The key of an event is `source` plus `id`, as CloudEvents and OpenMeter deduplicate. A bare message id would give two meters of one message one `id`.

| Who removes repeats | By |
|---|---|
| The writer | The message id, `metadata.uid`, which it remembers for 14 days. So a usage fact is written exactly as often as its security record. |
| The [consumption stream](#the-consumption-stream) | The event's `id`, inside its duplicate window |
| A consumer of that stream | `source` and `id` |

The emitter's call fails if the transport does not accept the message durably.

## What the writer checks

The writer reads the envelope with the emitter module's `SplitPayload` ([0022](../decisions/0022-the-usage-envelope.md)), checks the record as any record, and then each event against the record:

- the event is RFC 8785 JSON, with no member but those above, `specversion` `1.0` and `datacontenttype` `application/json`;
- the id is the record's `metadata.uid`, a slash and the position, and the `source` is the component of the record's `actor.user.uid` (`<component>@<scope>`);
- the `time` is the record's time;
- the meter is one that the catalogue's `action_meters` names for the record's action ([0028](../decisions/0028-the-catalogue-names-the-meters-of-each-action.md)) and a `Meter` document declares, not retired, recording the record's outcome, with the event's unit;
- the amount is an integer within plus or minus (2^53 - 1);
- the customer and the product are present, and the organisation, if present, is not empty;
- `original_id`, if present, is a canonical UUIDv7 made before the record's `metadata.uid`. The writer does not compare it with the record's own `original_id`, and does not look the old id up;
- no field holds personal data: the customer, the organisation and the product have their form above, the `subject` and the request id have the form of an id (the type `ident` of [the action table](action-table-and-catalogue.md#value-types)), and none holds an `@` between two non-empty parts, with or without a dot after it, or a pseudonym anywhere in it ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)).

A message that fails any of these fails whole, security part included. It is refused with the reason `usage`, and the path names the member at fault (`usage[<n>].data.customer_id`), never a value. An envelope that `SplitPayload` refuses, and any envelope when the `AuditLog` declares no usage log, is refused with the path `usage`.

## The entry in the usage log

The usage log is a log of its own, with the same layout as the security log ([log layout](log-layout.md)). It has no index. An entry is RFC 8785 JSON ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)):

| Member | Holds |
|---|---|
| `entry` | `usage` |
| `id` | The event's id, `<uid>/<n>` |
| `metadata.uid`, `metadata.tenant_uid` | The record's id and tenant. No `tenant_uid` when the record names none ([0025](../decisions/0025-a-record-with-no-tenant.md)). |
| `time` | The time of use: the record's time, in milliseconds |
| `type` | The meter |
| `sealed` | The event, sealed under the evidence key of the record's tenant at `[scope, tenant or "-", "audit-entry", "<project>/usage/<log>/<uid>/<n>"]` |
| `writer.instance`, `writer.recorded_at` | The writer's stamps: its instance and the time it recorded the entry, in milliseconds |

The usage log takes a batch only when the batch took a usage event, and the batch ends with a seal entry of the audit log's shape whose `records` counts the usage entries. Refusals are counted once, in the audit log's seal entry.

**A seal entry of the usage log may void events.** After a crash between the two logs, a usage event can be in the usage log while its record is not yet in the audit log; it is held until its message comes again. When that message is refused instead, the usage log's seal entry of that batch lists the event ids in `void`, sorted, even if the batch took no other usage event. **Every reader of the usage log subtracts the voided events** from its totals, counts and exports ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)). A reader that reads in order holds back what it reports until it has read the seal entries after an event, or corrects it.

## The time of a fact

A usage fact carries two times: the time of use (`time`), and the time the writer recorded it (the writer's stamp, never the emitter's).

| Case | The fact counts at |
|---|---|
| The time of use is not earlier than the recorded time by more than 72 hours, and not later by more than 5 minutes | The time of use |
| Otherwise | The recorded time. The reader marks it `time_adjusted`. |

audit closes no period. A reader that assigns facts to periods uses its own calendar.

## Meters

| Property | Rule |
|---|---|
| Name, unit, kind | Fixed from the first release. A change is a new meter. |
| Kind `count` | Amounts add up over any span |
| Kind `gauge` | An absolute sample. The meter declares how samples combine: `avg`, `max` or `last`. |
| Outcomes | The meter declares the outcomes it records. The default is `success`. |
| Retired | A retired meter stays readable, and no release emits it. |

A reader never merges two meters.

## The consumption stream

When the writer is given a consumption stream, it republishes each usage event of a message it stored, after the state and the checkpoints are durable and before it acknowledges the message ([0033](../decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)).

| What | Holds |
|---|---|
| Subject | `<ns>.usage.<product>`, in a stream of its own that the deployment made |
| Message `id` | The event's `id`, `<message id>/<n>`. atoom's NATS driver sets the header `Nats-Msg-Id` to it, so the stream drops a repeat inside its duplicate window. |
| Message `payload` | The event above, byte for byte as the emitter built it and the writer checked it: in clear, with opaque ids and no personal data |
| Published | Only the events of a message the writer stored. A refused, quarantined or voided message publishes nothing. |
| Delivery | At least once. A consumer is idempotent by `source` and `id`. No order across messages. |
| Truth | Never invoice truth. The sealed usage log is, read through the reader's export with the voided events subtracted. |

The writer's flags are in [writer/](../../writer/README.md); the ids that owe a publication are in [the writer's state](writer-state.md#the-state).

## Released and planned

Released: the consumption stream of the writer, off by default; the usage part of the Go and Rust emitters, which build these events from one call and pass the shared [usage vectors](../../emitter/README.md#the-vectors) ([emitters](emitters.md)); the writer's checks of a usage part, the usage log, and the registration of both kinds in one write of its state ([writer/](../../writer/README.md)). Planned: the readers' period rule ([plan](../plan.md) step 3), and the reader's rule for a repair: it does not count one whose `original_id` is already in the log ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)).
