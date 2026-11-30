# 0030. A held usage event whose message is refused is voided in the usage log's seal entry

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30). Partly supersedes [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md).

## Context

[0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md) writes the usage log of a batch before its audit log. A start adopts what a crash left in both logs, and holds a usage event that it adopted without its record (`usage_held`). When the message comes again, the writer stores its record and skips the held events.

0029 left one case to a consequence: "A message that is refused when it comes again, for instance under a newer catalogue, leaves its held events without a record for good." Usage is billing evidence ([0006](0006-the-usage-class.md)). An event without a record is a use that the audit log never says happened, and a reader that sums the usage log would count it. Nothing in the usage log tells such an event apart from one whose record is still to come.

A review of the usage path (2026-11-30) found no case that loses or doubles usage, but asked for this one to be closed. It also found three smaller gaps:

- a start that adopts a record kept the events an earlier start held for it;
- a writer whose lease was lost while it wrote the usage log went on to the audit log;
- the checks for personal data let through an e-mail address with no dot after the `@`, and a pseudonym behind a prefix such as `x:`.

## Decision

The maintainer chose to void the events in the seal entry (option B).

### The void

- **When a message whose usage events are held is refused when it comes again, the writer voids those events.** The usage log's seal entry for that batch lists their ids, sorted, as `void`. The same put of the state forgets them from `usage_held`.
- **The usage log takes a batch for a void** even when the batch took no usage event. Its seal entry then has `records` 0 and the `void`.
- **A void is final.** An event is voided once, and its message is in the quarantine with the reason of its refusal.
- **Every reader of the usage log subtracts the voided events.** A total, a count or an export of the usage log leaves out an event whose id a later seal entry voids. A reader that reads the log in order meets the event before its void, so it must hold back what it reports until it has read the seal entries after it, or correct what it reported.

### The smaller fixes

- **A start that adopts a record clears the held events of its message.** An earlier start held them, and the record is now in the audit log.
- **The writer checks its lease between the two logs.** A writer whose lease was lost while it wrote the usage log writes nothing to the audit log. The replica that takes over adopts the usage events and holds them, as after a crash.
- **The personal-data checks of a usage part are tightened.** An identifier, a `subject` or a request id is refused when it holds an `@` between two non-empty parts, with or without a dot after it, or a pseudonym (`p1.<YYYYMM>.<22 base64url characters>`) anywhere in it. The emitters refuse the same.

### What this overtakes in 0029

The consequence "A message that is refused when it comes again ... leaves its held events without a record for good" now reads: such events are voided in the usage log's seal entry, and every reader subtracts them. Everything else in 0029 stands.

### Built and planned

Built: the void, the clearing at a start, the lease check between the logs and the tightened checks, in the writer ([writer/](../../writer/README.md)). Planned: the readers' subtraction of voided events, with the reader ([plan](../plan.md) step 3).

## Consequences

- No usage event stays in the usage log as a counted use without a record. It is either completed by its record or voided.
- A reader of the usage log cannot sum entries alone. It must read the seal entries and apply their voids. A reader that ignores `void` over-counts by the voided events.
- A void comes only after a crash between the two logs, followed by a refusal of the same message when it comes again. Both are rare, so a void is rare.
- A held id that expires with the window of the hot ids (14 days, on a trusted clock) is not voided. If its message never comes again, the event stays a use without a record. If its message does come again after the window, which only a clock that was wrong while reported synchronised allows, its events are written a second time. This is the same gap as an expired hot id that lets a repeat through ([writer state](../reference/writer-state.md#the-window-and-the-clock)).

## Roads not taken

- **A: leave the events, as 0029 did.** Nothing to build, but a sum of the usage log counts a use the audit log never records.
- **C: write a compensating usage event with the negative amount.** It keeps a plain sum right, but it is a usage event that no emitter built and no record backs, and a gauge has no negative sample.
- **D: store the refused message's record anyway, to complete its events.** The record is refused for a reason, such as a catalogue that no longer has its action, and storing it would break that rule.
