# 0044. The consumption stream goes when the reader gives usage totals

Status: accepted, 2026-12-31 (the owner's decision, 2026-12-31). Partly supersedes [0012](0012-search-and-the-reader-api.md): how the usage log is read. It sets the end of [0033](0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md), which stands in full until the reader's call for usage totals is released. Not built yet.

## Context

- **0033 gave billing a stream because there was no reader.** The writer republishes accepted usage in clear, so that a product's bill job can add it up. No known deployment turns it on, and no program reads it.
- **The stream has a price.** The writer's acknowledgement depends on it, the writer's state carries the ids that still owe a publication, and amounts and customer ids travel in clear a second time.
- **It was never the truth of an invoice.** 0033 says so: the invoice comes from the sealed usage log, with the voided events taken off. So a bill job needs the reader in any case.
- **Live numbers have another source.** What a customer has used so far in the period, about right and at once, is what a product's quota counters show ([0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)).

## Decision

### The reader gives usage totals

- **The reader gets one more call: the usage of one customer in one span of time.** It answers with one total for each meter.
- **The total is made from the sealed usage log,** entry by entry:
  - voided events are taken off ([0030](0030-a-held-usage-event-whose-message-is-refused-is-voided.md));
  - each event id counts once, however often it is met;
  - a count is summed, and a gauge is combined as its `Meter` document says ([0007](0007-meters.md)).
- **The caller names the span.** audit still has no billing calendar, closes no period and holds no price ([0007](0007-meters.md)). Which of an event's two times decides follows 0007.
- **The answer says how far it goes:** the checkpoint of the usage log that it was made from. A bill can then be made again, or checked, from the same entries.
- **It needs no search index.** The usage log still has none.

What this does to the words of 0012: "It is read through the reader's get and export" now reads "It is read through the reader's get, its export and its call for usage totals".

### The stream goes after that

- **The writer drops the stream in the first release after the one that has the call.** The flags, the state field `usage_to_publish`, the publication and its tests go together. REQ-AUDIT-273 to REQ-AUDIT-276 are withdrawn in that change, and 0033 moves to `archive/`.
- **Until then nothing changes.** The stream stays, off by default. No new consumer should be built on it.
- **A deployment that turned it on** moves its consumer to the call first. The writer then refuses the removed flags at its start, so nobody loses the stream in silence.

Open: the name of the call and its exact form. They are settled with the reader.

## Consequences

- A product without a ledger of its own makes its bill with one call after the period ends.
- The writer's acknowledgement depends on one stream less, and its state has one field less.
- The totals are as fresh as the last checkpoint, but reading them costs a walk over the entries of the span. They suit a bill, and not a page that is loaded often.
- Every read of usage opens entries under the tenant's evidence key, so it goes through the reader's access check and leaves a record.

## Roads not taken

- **Drop the stream now.** A product that must bill before the reader exists would have nothing.
- **Keep both for good.** Two sources of one number, of which one is only nearly right, and a dependency in the writer for it.
- **Totals kept by the writer.** The writer would carry sums in its state, and a mistake in them would need a repair that the log itself does not need.
