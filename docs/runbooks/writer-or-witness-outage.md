# Recover from a writer or witness outage

## Purpose

Bring the write path back after the writer, the queue or the object storage was down, and know what was and was not lost. Witnesses are planned; the parts about a witness describe how it is meant to work.

## Preconditions

- You know the transport driver of the installation: the released writer reads NATS JetStream itself, or a driver beside it over a socket, such as a spool. Know whether the emitters publish straight to the queue or keep a spool.
- Access to the writer's log, and to the metrics of your queue ([alerts](../reference/telemetry-and-alerts.md)). audit publishes no metrics of its own yet.

## Before you start

- **Nothing the transport answered was lost.** A transport answers an emit only when the message is durable. A message waits until the writer seals it and acknowledges it.
- **What fails depends on the class.**
  - An operation that produces a **usage** record, or that issues a credential, **fails** while the transport cannot accept the record. The operator sees an error, and nothing is silently missing.
  - A **best-effort** security fact is lost if the transport refuses it (a full or absent spool). The emitter counts the loss and reports it in the tenant's next record.
  - A **tightening change**, such as a revocation, never waits.
- **The writer may be down while the spool is healthy.** Then emits are accepted and nothing is lost.
- **A rollout is a pause with a spool, and a backlog with a queue.** The writer resumes from the oldest message not yet acknowledged, and its state removes the repeats of a batch in flight.
- **Records written after an outage keep their time of use.** The recorded time shows the delay.

### How long a message may wait

**14 days, on every part of the way.** The writer remembers ids for 14 days and quarantines an older message as `stale`. So:

- **The queue keeps a message for 14 days.** For NATS JetStream that is the stream's maximum age; SQS allows at most 14 days. A queue that keeps less loses messages while the writer would still take them, and nobody is told: the queue drops them, and they are neither in the log nor in quarantine.
- **The size of the queue is enough for 14 days of messages.** A stream that is full and discards the oldest message loses it in the same silence. A stream that refuses new messages instead makes the emitters fail, which is seen.

### A product with an outbox

A product that builds a message, stores it and sends it later ([emitters](../reference/emitters.md)) keeps the stored row after it is sent, for at least 14 days and better for 30.

- **Why.** "Sent" means that the queue has the message, not that the log has it. If the queue loses it, the stored row is the only copy.
- **Sending a row again is safe.** The writer takes a message id once. A message older than 14 days is quarantined as `stale`, and is never counted twice.
- **A row older than 13 days is not sent.** `SendMessage` refuses it with `too_old`, also when it was sent before and is sent again. An unsent row then waits for a person, who [repairs it](../reference/emitters.md#a-repair-names-the-message-it-stands-for) with a new message that names its id. So put lost rows back within 13 days. The alert on the oldest unsent row comes after an hour, not after days.
- **A relay stops a little before 13 days.** It checks the age before it sends, and a message needs some time on its way. So its limit is 13 days less the time for which it holds a row it has taken to send.
- **After a wrong clock, correct the clock first** and then put the refused rows back as unsent. In the other order they are refused again at once.
- **The name must be the same on both sides.** The writer compares the component and scope in the record with the emitter that the transport names (`--emitter` of the transport's driver), and refuses a difference as `emitter`. Nothing before the writer checks it.

## Steps

### 1. Tell which part is down

| Signal | Means |
|---|---|
| Messages wait in the queue and none is acknowledged, and no new checkpoint appears | The writer is down or stopped |
| No messages wait and no new checkpoint appears | The log is idle: not a fault |
| A record of a product carries a count of lost facts, or the emitter's `Lost()` grows | Best-effort facts failed to deliver: the queue or spool was full or absent |
| Usage operations fail | The transport does not accept records |
| Cosignature age grows (planned) | A witness or its link is down |
| The writer exited with an error that names a segment, or `ErrStateTooLarge`, or a fence conflict | See below |

Verify: you know whether facts were lost, and since when. Roll back: none.

### 2. Restore the part

**The writer is down.** Start it. It reads its state and the newest checkpoint, adopts the entries of a crashed batch, and resumes the transport from the oldest message not yet acknowledged. After a failure it opens the stream again after 1 second, then 2, doubling to 30 seconds. Verify: a new checkpoint appears and the number of waiting messages falls.

**The queue lost messages** because the writer was down for longer than the queue keeps them. Send the rows of the products' outboxes again, from the time when the writer stopped. The writer drops those it has. For a product without an outbox the messages are gone: tell its owner the hours.

**The transport is full or absent.** Restore the disk or the queue. Messages the emitters already took are kept. Messages that were refused are lost if best effort, and the counted note says how many.

**The NATS stream is filling or full** (`AuditStreamFilling`, `AuditStreamNearlyFull`). Raise the stream's byte limit (`max_bytes`), in the configuration that made the stream. Do not wait: acknowledged messages stay in the stream until they age out, so a working writer makes no room, and a full stream that discards new messages refuses every one. Verify: the fill ratio falls below 0.7 and emits succeed. Roll back: none needed, a higher limit loses nothing.

**The seal host refuses the writer a new key.** The writer's log shows `permission_denied`, reason `create`, and the same batch comes again. Each caller of a seal host may make `--caller-new-keys-per-hour` new keys in an hour, 1000 by default ([the limits of a caller](../../seal/README.md#the-limits-of-a-caller)). When one batch asks for more new tenants' keys than the writer's share allows, the whole batch is delivered again until the share refills, records under existing keys included. It ends by itself: the keys made before a refusal stay, and the share fills again steadily, at the default one key in 3.6 seconds. To end it sooner, raise the flag on the seal host and restart it. First check that the tenants are real: a product that names tenants which do not exist fills the store of wraps. Other projects are not held up. Verify: a new checkpoint appears. Roll back: set the flag back.

**The blob store is unreachable.** The writer cannot make anything durable, so it acknowledges nothing. Emits wait in the transport. Restore the store. Credentials that were refused with 401 or 403 are read again once without a cache, so a rotated credential recovers by itself.

**The writer stopped on a damaged segment.** A segment of remembered ids that the state names is missing or differs. The error names the segment. Restore the object from the bucket's backup or version history. No tool rebuilds a segment from the log yet. The writer stays stopped until the object is back, and the batch it needed is delivered again.

**The writer stopped with `ErrStateTooLarge`.** The writer has no trusted clock, and its state reached 3 MiB. It warned from 1.5 MiB. The fix is a time source (next section). Once the clock is trusted the next seal drops every hour older than the window, and the state shrinks.

**A stale holder's bundle.** Under a lease the writer stopped with the fence's error "a stale holder's bundle; the log cannot go on; start a new log", which names a full bundle or hash tile. A replica that lost its lease created it after the takeover ([writer state](../reference/writer-state.md#the-lease-and-its-epoch)). The log cannot go past that index, and the object must not be deleted. Start a new log for the project: give the `AuditLog` a log with a new id and origin, and keep the old log for verification up to its last checkpoint. Verify: the new log's first checkpoint appears, and the old log verifies. Roll back: none.

**The writer keeps losing its lease.** The log says `this replica lost the lease: it stops writing`, with the reason in `why`. Nothing is lost: another replica takes over and the transport delivers again ([writer state](../reference/writer-state.md#the-lease-and-its-epoch)). Look at the lease store (is it reachable, and how slow are its writes) and at the load and the network of the replicas. Verify: no further loss in an hour. Roll back: none.

**A fence conflict.** A second writer believes it owns the log, or a restore ran twice. Stop one of them. The conflict is an error and not a fork, because every object is created only if absent. Then [verify the log](verify-a-log.md).

### The clock is not trusted

The writer trusts its clock only when the kernel answers and does not say it is unsynchronised, and the wall clock has not stepped. When it does not, it accepts and remembers: it neither refuses by time nor forgets an id. The seal entry says `time_checks` `run: false` with `unobserved`, `unsynchronised` or `stepped`. Give the node a time source. A step that holds for 30 minutes with the kernel calling the clock synchronised becomes the new anchor.

### The witness is down

Witnesses are planned. This is how the writer is meant to behave.

The log keeps sealing. Only the window in which the writer alone vouches for the log grows. Restore the witness. The writer asks again for the latest checkpoint every 5 minutes while the log is idle, and every new checkpoint at most every 5 seconds. Older checkpoints that no witness cosigned stay uncosigned: a later cosigned checkpoint shows that the log grew consistently. A restore must not bring a witness back to an older state: re-register the node with its peers. Verify: the cosignature age falls.

## Afterwards

- Run `audit-writer verify` over the log ([Verify a log](verify-a-log.md)).
- If facts were lost, the records that were counted are in the tenants' next records as the note of lost facts, and in the callers' journals, and nowhere else. Tell the owners of the emitting products.
- If usage operations failed, tell the product: its operations failed and did not happen.
- After a long outage, check [quarantine](handle-quarantine.md): messages older than 14 days are quarantined as `stale`.
