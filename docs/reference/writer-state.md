# Writer state

The decision is in [0008](../decisions/0008-the-log.md), and the order of the two logs in [0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md). The writer keeps one object, `state/writer-state`, in the project's bucket. A conditional put replaces it. It registers the sealed batches of both log kinds and the ids the writer has sealed, so that a message the transport delivers again is dropped.

## The problem

One object that holds every id of 14 days cannot last. At the top rate of the design, 51 messages a second, 14 days hold 61.7 million ids. At about 66 bytes an id that is 4 GB in one object, and the blob port takes at most 4 MiB in one request. The volume the design is sized for (about 75,000 messages a week, so about 150,000 ids in 14 days) already passes the limit after about six days. A writer that cannot put its state stops, and every restart fails again on the same put.

## The state

| Part | Holds |
|---|---|
| Sealed batches | For each log kind, the batch that the latest checkpoint covers |
| Held usage events | `usage_held`: the ids (`<uid>/<n>`) of usage events that a start adopted from the usage log while the audit log did not hold their record. The repeat of their message stores its record and skips them, and they leave the list in the same put. A start that adopts their record clears them, a refusal of their message voids them ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)), and a held id is also forgotten with the window of the hot ids. Absent when empty ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)). |
| Usage to publish | `usage_to_publish`: the ids (`<uid>`) of stored messages that carry usage events and whose events are not yet known to be on the consumption stream ([0033](../decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)). The put that stores a batch adds its messages with usage; a later put drops those that this process has published. A repeat whose id is listed is published again before it is acknowledged. Absent when empty, and always absent when no consumption stream is configured. |
| Hot ids | The ids of the latest batches: at most 1,024, and the batch that crosses it (1,280 with a batch of 256). 39 bytes each in the JSON. When they pass 1,024, the writer spills all of them to segments. |
| Segment references | For each segment: the hour, the count and the digest, about 63 bytes each |
| `head` | The newest id time sealed on a trusted clock. It is evidence and not a ratchet: it can only make the writer forget less. |
| Format | `format` 2. A state of the first format (every id listed) is read once into the hot ids, and the next commit spills them. A writer of the first format refuses a state of format 2. |
| `epoch` | The epoch of the lease of the writer that put the state ([below](#the-lease-and-its-epoch)). Absent for a writer without a lease, so its state is the bytes it was before the lease. |

## Segments

- **Where:** `state/seen/<hour>-<digest>`. The hour is one hour of UUIDv7 time. The digest is the first 128 bits of the SHA-256 of the segment's bytes, in hex.
- **Form:** sorted ids, 16 bytes each after an 8-byte header, at most 131,072 ids (2 MiB).
- **Created once.** The same ids give the same bytes and the same name, so a write repeated after a crash is the same write. An object that is there under the name with other bytes is not the writer's: the writer stops with an error that says so, and not with the fence's.
- **Merging.** A spill merges, first, every hour that holds more than 8 segments of fewer than 131,072 ids. This is never skipped, and it is what bounds the state. Then it merges the oldest hours that ended more than an hour ago and still hold more than one small segment, at most 4 hours in a spill. A full segment is not read again.
- **A check** loads the segments of the id's hour and no others: the hot ids first, then a binary search in each segment of the hour. A start loads no segment. The writer keeps up to 32 MiB of segments in memory, least recently used first.
- **The order:** the writer writes the usage log's bundles and tiles, then the audit log's, creates the segments, then puts the state once on its entity tag, then signs each log's checkpoint. A crash leaves the old state or the new one and, at worst, a segment that nothing names. The entries of a crashed batch are adopted at the next start, in both logs and in one put of the state, and the ids of their records join the hot ids. A usage event adopted without its record is held, so that the repeat of its message does not write it again ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)).
- **No id is lost or taken as new.** A segment that the state names and that is missing, or whose bytes are not the digest, stops the writer with a fatal error that names the segment. It is never counted as "not seen".
- **The writer has no delete right.** A segment that the state no longer names is an expired object, and it goes with the expiry that the project's lifecycle declares.
- **A damaged segment costs a stop,** not limited to its hour: the batch that needed it is not acknowledged and is delivered again, and a missing small segment also fails the merge of its hour. The ways back are a copy of the object (the bucket's backup, or its version history), or none. No tool rebuilds a segment from the log, whose entries carry their ids in the clear. That tool is a planned follow-up.

## The window and the clock

- **A check comes before the lookup.** A message is checked for form and time first, and looked up only if the checks take it, so a quarantined message never reads a segment.
- **The window is the writer's clock, and only while the clock is trusted.** On a trusted clock:
  - a message whose record time or id time is more than 14 days behind the clock is quarantined as `stale`;
  - one more than an hour ahead of it is quarantined as `future`;
  - a message whose id time is more than two minutes from its record's time is quarantined as `schema`, on any clock.
- **The clock is trusted** when the kernel answers and does not say it is unsynchronised, and the wall clock has not moved against the clock that does not step by more than an hour since the writer took it as right. A step that holds for 30 minutes with the kernel calling the clock synchronised becomes the new anchor, so a clock set by time synchronisation or by an operator is trusted again without a restart.
- **The writer drops an id or a segment only on a trusted clock,** and then only when the cutoff, the clock less 14 days but never later than `head` less 14 days and an hour, has passed it.
- **On a clock that is not trusted the writer accepts and remembers.** It neither refuses a message by its time nor forgets an id, and it does not stop. The seal entry of every batch says whether the checks by the clock ran: `time_checks` is `{"run": true}`, or `{"run": false, "why": ...}` with `unobserved` (the kernel did not answer), `unsynchronised` or `stepped`. The writer logs a warning when the clock stops being trusted, every 10 minutes while it lasts, and when it is trusted again.
- **What this does not cover.** A clock that is wrong and reported synchronised when the writer starts, and stays wrong, is taken as right: the expiry may drop the ids of up to the size of the error (at most 14 days), and a repeat in that window is written twice. A node with no time source never has a trusted clock: nothing is forgotten, so the 14-day window does not bound the state. It grows by about two references an hour at the top rate and reaches the 3 MiB the writer puts after about 2.8 years (5.5 at the sizing volume). The writer warns from half of that and again at every tenth more, and stops with `ErrStateTooLarge` at the limit. The remedy is a time source: once the clock is trusted, the next seal drops every hour older than the window and the state shrinks at once.
- **A held usage event has the same gap.** A held id is forgotten with the hot ids, on a trusted clock only. If the message of an expired held id comes again, which only a clock that was wrong while reported synchronised allows, its usage events are written a second time, as a repeat of an expired hot id is. A held id whose message is refused when it comes again is voided instead, and is not forgotten unseen ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)).

## The lease and its epoch

The decision is [0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#one-active-replica-by-lease). A project's writer may run as two replicas, of which the one that holds the lease writes. A writer without a lease, such as one per node on a board, works as before.

- **The lease is one item of the store port** at `audit-writer/<scope>/<project>/lease`. Its bytes name the owner, the expiry and the number of the write among the owner's writes, so no two writes of one replica have the same bytes. The owner is the replica's name and a random part drawn at start. The expiry is in milliseconds of the holder's wall clock, and it is there for people: no replica decides by another replica's clock. The item's version is the store's. The item is never deleted and has no expiry in the store, so its version only grows.
- **A conditional write under the version guard** creates the item (it must be absent), and renews or takes it (it must be at the version the writer read or last wrote). A store that does not declare strict durability is refused at start.
- **The figures:** a lease of 30 seconds, renewed every 10 seconds, with a margin of 5 seconds. They are set by `audit-writer`'s `--lease-duration`, `--lease-renew` and `--lease-skew`, with `--lease-store`. A renewal period over a third of the lease is refused, and so is a lease, a period or a margin that is not more than zero.
- **The holder's stop point** is two thirds of the lease after the last confirmed renewal was sent, counted on the clock that does not step. Every blob write of the holder carries the stop point as its deadline, so nothing it sends reaches the blob after it. A write that reaches the stop point fails as a lost lease: the holder becomes a standby and does not exit.
- **The holder stops at once** at its stop point, or when a renewal finds that another replica wrote the item. It stops taking deliveries, abandons its batch without acknowledging it, writes nothing more and closes its stream. It is then a standby.
- **A lost reply does not lose the lease.** When the reply of a renewal does not come, or a renewal finds that the version moved, the holder reads the item. If the item still names its own owner id, a write of its own landed, and it keeps the lease with that version. Only when the item holds the very bytes of the renewal whose reply was lost does that renewal confirm the lease from when it was sent. Other bytes of its own mean an earlier write landed late: it confirms nothing and renews at once. A take whose reply was lost is taken back at once, with a new epoch.
- **A standby** opens no stream of the transport and writes nothing. It takes the lease over only when the item's version has not changed for the lease plus the margin, counted on its own clock that does not step from when it first saw that version. It takes over by a conditional write on that version. The version that write makes is the **epoch** of its hold. A renewal raises the item's version and leaves the epoch as it is, so a later holder's epoch is above every version an earlier one wrote.
- **The gap.** Between the old holder's last write and the takeover lie at least a third of the lease plus the margin: 15 seconds with the defaults.
- **The epoch is in the state, every checkpoint and every seal entry:** `epoch` in the state, the extension line `epoch <n>` of the checkpoint ([log layout](log-layout.md#a-checkpoint)), and `writer.epoch` in the seal entry. A new holder writes its epoch into the state at the takeover, before any object it writes beyond those that the entries it adopts determine. A writer without a lease writes none of the three.
- **The fence of the epoch.** A writer refuses to put a state, sign a checkpoint or move a pointer when the state names a higher epoch than its own lease. The refusal names both epochs. A writer without a lease counts as epoch 0, so it refuses a log that a holder wrote. Under a lease the writer also reads the state before the first object of each batch, and stops there when another writer has put it since. The blob is still the fence ([0008](../decisions/0008-the-log.md#the-write-once-fence)); the epoch makes the refusal say why.
- **A late write of a stale holder.** A stale holder may have passed that read, and its deadline, before the takeover. It can then still create the write-once objects of its batch before its put of the state loses. It cannot sign a checkpoint or move a pointer, but the objects stay:
  - A **partial bundle** beyond the log that does not continue it is not the log's. A start skips its width and takes the widest partial that continues the log. A batch must not end at that width. It steps over the width in two or more groups, each with at least one record and its own seal entry. A batch that cannot step over it (one record, or a seal entry alone) is given back and comes again with the messages that arrive meanwhile. The partial hash tile of level 0 has the same width, so the same skip covers it.
  - A **full bundle** or full hash tile at the log's next index has one path, so no batch can step over it. **This is the known residual of the lease.** The writer stops with the fence's error, which names the path and says "a stale holder's bundle; the log cannot go on; start a new log". The deadline and the gap make it unlikely: it needs a write that reaches the blob more than 15 seconds after it was sent. See [the outage runbook](../runbooks/writer-or-witness-outage.md#2-restore-the-part).
- **A switch loses nothing.** A batch that the old holder sealed but did not acknowledge is delivered again to the new holder and dropped as a repeat by its ids. A batch that it half wrote and that continues the log is adopted by the new holder at its start, as after a crash.

## The arithmetic

At the top rate of the design (51 messages a second, a batch of 256 every 5 seconds, 14 days):

| | One object of ids | State and segments |
|---|---|---|
| Ids in 14 days | 51 x 86,400 x 14 = 61,689,600 | the same |
| Bytes of ids | 61.7 million x 66 = 4.07 GB in one object. The limit holds 63,500 ids, which this rate fills in 21 minutes. | 61.7 million x 16 = 987 MB, in segments |
| The state object | 4.19 MB, then refused | at most 114,761 bytes for ids that arrive in time order on a trusted clock: 1,280 hot ids and 1,028 references. Typically 92 KB. |
| Bytes put per seal | 4.19 MB, which is 72 GB a day at 17,280 seals | at most 115 KB, which is 2.0 GB a day |
| Largest object | the state, over the limit | a segment of 2,097,160 bytes, half of the request limit |
| Where the 3 MiB is reached | 63,500 ids | 47,600 references: 18.6 million ids an hour, 100 times the top rate |

The writer does not put a state over 3 MiB. It stops with `ErrStateTooLarge`, naming the bytes, the hot ids and the segments, so a state that cannot fit is a clear stop and never a loop on a refused put.

The 114,761 bytes do not hold in three cases: ids out of time order (an hour may hold 8 small segments besides its full ones before it is merged, so the state is at most about 265 KB), a clock that is not trusted, and a rate above the top rate. The merges the bound needs are not capped, so one spill can rewrite up to 338 hours of 2 MiB (0.7 GB). Only the compaction of closed hours that no bound forces is capped. The recovery at 5,160 messages a second and more is a second level of segments, which this design does not build because nothing needs it.

Requests: a segment is one create and, when it is not in memory, one read. At the top rate that is about 180 creates an hour, about 4% more requests than the seals already make. On S3 a create is a `PutObject` with `If-None-Match: *` and a read a `GetObject`. The `fs` driver takes a temporary file, an fsync and a `link()`.

The state size is measured with the real JSON of the writer at that bound, and the bound on the references of an hour by a run of the real merges at a hundredth of the scale. The bytes put in segments come from a simulation of one hour at this rate and are **estimates** until an installation runs at it.

## Built

All of this is built in the writer, which moved here from sluis with these rules unchanged ([writer/](../../writer/README.md), [0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md)); sluis's frozen copy runs the same rules until sluis switches, and writes no usage log. The usage log's position, the held usage events and the order of the two logs are built in audit's writer ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)). The lease and its epoch are built in the writer's package and are audit's alone: sluis's writer has none. The segment-rebuild tool is planned.
