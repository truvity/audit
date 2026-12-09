# 0029. The writer writes the usage log first, and holds the usage events whose record a crash did not write

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30). Partly supersedes [0008](0008-the-log.md). Partly superseded by [0030](0030-a-held-usage-event-whose-message-is-refused-is-voided.md): the held events of a message refused when it comes again are voided in the usage log's seal entry. Partly superseded by [0033](0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md): when a consumption stream is configured, a message with usage is acknowledged after its events are published.

## Context

[0006](0006-the-usage-class.md) and [0008](0008-the-log.md) say that the writer registers the sealed batches of both log kinds in one conditional write of its state, and that a crash leaves both or neither, so the two logs never disagree about which messages were written.

The writer does not roll a crashed batch back. Every object of a log is created once, so the entries of a crashed batch cannot be written again with other bytes. At its next start the writer adopts the entries it finds beyond the state, and their ids join the remembered ids ([writer state](../reference/writer-state.md)). With one log that is safe: the transport delivers the message again, and the writer drops it as a repeat whose record is already in the log.

With two logs, a crash can fall between them. If the audit log is written first, a crash can leave a record whose usage events are missing. Its message is then dropped as a repeat, and its usage is lost, against [0006](0006-the-usage-class.md). If the usage log is written first, a crash can leave usage events whose record is missing. Their message is then stored again, and its usage is doubled. The records left this open.

Two smaller points were open too. [0008](0008-the-log.md) says that each batch ends with a seal entry, and that a batch that refused messages is sealed, but not what the usage log's seal entry counts. The [record format](../reference/record-format.md) says only that a usage entry "has the same form, with the event `type` in clear".

## Decision

### The order, and the held events

- **A batch writes the usage log first, then the audit log.** The usage log's bundles and tiles come first, then the audit log's, then the one conditional put of the state that registers both logs' positions and the ids sealed, then each log's checkpoint and pointer. The acknowledgement still comes last.
- **A start adopts the entries a crash left in both logs.** A record found in the audit log has all its usage events behind it, because the usage log was written first, so its id joins the remembered ids as before.
- **A usage event adopted without its record is held.** The state gains a list of event ids, `usage_held`. The adoption and the list are registered in one put of the state.
- **The repeat of the message stores its record and skips the held events.** Its record is checked and written to the audit log as any message's. Its usage events whose ids are held are not written again, and the ids leave the list in the same put of the state. So the usage log holds each event once, and the audit log holds the record once.
- **A held id is forgotten with the window of the remembered ids** (14 days, on a trusted clock), if its message never comes again.

### The usage log's batch

- **The usage log takes a batch only when the batch took a usage event.** A batch without usage, a batch that only refused messages, and a batch whose usage events were all held leave the usage log as it is, so an idle usage log signs nothing.
- **The usage log's seal entry has the shape of the audit log's.** `records` counts the usage entries of the batch, and `duplicates` counts its events that were held. A refusal is traced once, in the audit log's seal entry: a refused message is refused whole and writes nothing to the usage log.

### The usage entry

- **The clear envelope of a usage entry** holds `entry` (`usage`), the event's `id` (`<uid>/<n>`), `metadata.uid` and `metadata.tenant_uid` of its record (no `tenant_uid` when the record names none, [0025](0025-a-record-with-no-tenant.md)), `time` (the time of use, the record's time in milliseconds), `type` (the meter), and the writer's stamps `writer.instance` and `writer.recorded_at`.
- **The event is sealed under the evidence key of its record's tenant,** at `[scope, tenant or "-", "audit-entry", "<project>/usage/<log>/<uid>/<n>"]`, as a record is at its own id in the audit log.

### What this overtakes in 0008

"A crash leaves all of that or none, for both kinds at once" now reads: a crash leaves the logs and the state so that the next start adopts both logs and, with the held events, the two logs never disagree about which messages were written. The order of [0008](0008-the-log.md)'s "A batch is sealed when ..." gains the usage log before the audit log. Everything else in 0008 stands.

### Built and planned

Built: the order, the adoption of both logs, `usage_held`, the usage log's seal entry and the usage entry, in the writer ([writer/](../../writer/README.md)). Planned: nothing of this record.

## Consequences

- A crash at any point leaves each usage event stored once and each record once, after the transport delivers the message again.
- The state gains one list, which is empty but in the rare case of a crash between the two logs. It is left out when empty, so a state without usage has the bytes it had. A writer older than this record reads the state and drops the list, and it refuses every message with usage anyway.
- Until the repeat comes, the usage log may hold events whose record is not yet in the audit log. A reader that joins the two logs sees such an event without its record for that time. A message that is refused when it comes again, for instance under a newer catalogue, leaves its held events without a record for good. The refusal is in the quarantine and in the audit log's seal entry.
- The usage log is sealed less often than the audit log, and a batch with usage costs two signatures.

## Roads not taken

- **The audit log first, and a record whose usage is incomplete left out of the remembered ids.** No state change, but the repeat of its message writes the record a second time, so the audit log would hold a fact twice.
- **A start that refuses to run while either log has entries beyond the state,** until an operator acts. Nothing is ever doubled, but every crash between the logs is an outage.
- **One tree for both kinds.** One adoption, but [0006](0006-the-usage-class.md) and [0008](0008-the-log.md) decided two logs, with their own readers and retention.
- **A usage log sealed with every batch.** One rule for both logs, but an idle usage log would sign a checkpoint every 5 seconds while the audit log is busy.
