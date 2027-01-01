# 0021. The identifiers of a usage event are `customer_id`, `product_id` and `organization_id`

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30). Partly supersedes [0006](0006-the-usage-class.md) and [0017](0017-the-organisation-of-a-usage-record-is-optional.md). Partly superseded by [0049](0049-the-names-in-a-usage-event-have-one-form.md): the forms of `customer_id`, `product_id` and `organization_id` are narrower.

## Context

[0006](0006-the-usage-class.md) puts the identifiers of the customer, the organisation and the product in a usage event's `data`, and leaves their names open: **"Open: the names of the identifier attributes."** [0017](0017-the-organisation-of-a-usage-record-is-optional.md) makes the organisation optional and keeps the same question open. Both say the names are fixed with the first emitter.

The first emitter's usage part is step 2 of [the plan](../plan.md). It cannot build an event, and the shared vectors cannot fix its bytes, until the names are chosen. The names are permanent: a usage event is never rewritten, and every reader of the usage log keys on them.

`data` already has one identifier member, `request_id` ([usage event](../reference/usage-event.md)). The standards that a usage reader is likely to meet spell the word the US way: OCSF names its object `organization`, and CloudEvents and OpenMeter write "organization" in their specifications.

## Decision

- **The three members of a usage event's `data` are `customer_id`, `product_id` and `organization_id`.**
- **`customer_id` and `product_id` are required.** A usage event without either is refused ([0017](0017-the-organisation-of-a-usage-record-is-optional.md)).
- **`organization_id` is optional.** Absent is valid. Present and empty is refused ([0017](0017-the-organisation-of-a-usage-record-is-optional.md)).
- **The member name uses the US spelling, and the prose keeps "organisation".** The records and references go on writing "the organisation" in English text, and name the member `organization_id` in code and in events.
- **Each value is an opaque id and never personal data,** as [0006](0006-the-usage-class.md) says.

This closes the open question of [0006](0006-the-usage-class.md) and [0017](0017-the-organisation-of-a-usage-record-is-optional.md). Everything else in both records stands.

## Consequences

- The emitters build `data` with these names, and the shared vectors fix their bytes in Go and Rust alike.
- The writer checks these three names: it refuses a usage event without `customer_id` or `product_id`, or with an empty `organization_id`.
- A consumer of the usage stream groups by `customer_id` and `product_id` on every event, and by `organization_id` on the events that carry it.
- The prose and the member name differ in one letter. A reader who searches the records for "organisation" finds the rule, and one who searches the code for `organization_id` finds the member.

## Roads not taken

- **`customer`, `product` and `organization` without `_id`.** Shorter, but the member holds an id and not the thing, and `request_id`, the member beside them, already ends in `_id`. A reader would expect an object under a bare name.
- **The British spelling, `organisation_id`.** It matches the prose of these records, but OCSF, CloudEvents and OpenMeter spell the word with a `z`. A reader that joins usage events with them would meet two spellings of one key, and a typo in either direction would pass unseen.
