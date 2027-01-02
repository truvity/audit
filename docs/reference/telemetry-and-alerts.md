# Telemetry and alerts

This page says what to alert on before the first message is sent, and which metrics are planned.

What the pieces publish, and what to alert on. **This page is a proposal**, but for the [rule files](#alerts-that-need-no-code-of-audits) that are released. The metric names and thresholds of audit's own are fixed when the metrics of each program are released. The rules below are decided.

## Rules

- **Telemetry is OpenTelemetry's own environment and nothing else.** The pieces use the OpenTelemetry SDK of their language. Exporters and endpoints are `OTEL_*` settings. There is no telemetry key in a configuration document.
- **Telemetry is best effort and never the audit channel.** A failed export never fails a request. It is not a source of usage ([0007](../decisions/0007-meters.md)).
- **No metric is labelled by tenant.** A tenant is unbounded, and a label that grows with customers is a series count that grows with them. A tenant appears on a trace or in the log, where it costs nothing. The labels used here have a handful of values each.
- **A record points at a trace by id, and the trace never carries what the record says.** A trace may carry the record id in an attribute, so that someone who may read both can join them. Deleting traces never weakens the log.

## Metrics (proposed)

| Metric | Type | Labels | What it answers |
|---|---|---|---|
| `audit.emit.lost` | gauge | | The total of best-effort facts that failed to deliver, over all tenants ([0005](../decisions/0005-the-security-class.md)) |
| `audit.emit.refused` | counter | `reason` | Records that the emitter refused: a bug in the emitting code |
| `audit.transport.spool.depth` | gauge | | Messages waiting. The total is the sum over spools. An alert on one spool reads the maximum. |
| `audit.writer.checkpoint.age` | gauge | `kind` | Seconds since the latest checkpoint. An idle log signs nothing, so this alone is not a fault. Read it with the spool depth. |
| `audit.writer.sealed` | counter | `kind` | Batches sealed |
| `audit.writer.refused` | counter | `reason` | Messages refused and quarantined, by [reason](../runbooks/handle-quarantine.md#the-reasons), `erased` among them |
| `audit.writer.duplicates` | counter | | Messages dropped as repeats |
| `audit.writer.state.bytes` | gauge | | The size of the state object. The writer warns from 1.5 MiB. |
| `audit.writer.clock.trusted` | gauge | | 1 while the clock is trusted, 0 when it is not |
| `audit.writer.fence.conflicts` | counter | | Create-if-absent refusals that mean another writer exists |
| `audit.writer.seal.duration` | histogram | `kind` | The time to seal a batch, the signature included |
| `audit.witness.cosignature.age` | gauge | `log` | Seconds since the latest cosignature |
| `audit.seal.recovery.keys` | gauge | | Planned with the seal host's metrics: the recovery keys of the host. 0 means that a lost wrapping key loses every record ([0045](../decisions/0045-every-data-key-has-a-recovery-key.md)) |
| `audit.index.lag` | histogram | `partition` | Seconds from a checkpoint to its rows being in the index. The seal interval is its floor. |
| `audit.index.deferred` | counter | `reason` | Entries the indexer could not index: `retry` is tried again, `unreadable` was skipped |
| `audit.reader.requests` | counter | `call`, `outcome` | Calls and their outcomes, including `denied` |

## Alerts (proposed)

| Alert | Condition | What it means | Runbook |
|---|---|---|---|
| Spool growing | `audit.transport.spool.depth` rises and does not come back down | The writer cannot keep up or cannot write | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| Writer stopped | Checkpoint age grows while the spool is not empty | The writer is down, or stopped by a damaged segment or a state over the limit | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| Fence conflict | `audit.writer.fence.conflicts` increases | A second writer believes it owns a log | [Investigate a failed verification](../runbooks/investigate-a-failed-verification.md) |
| Witness silent | Cosignature age grows beyond the idle interval (5 minutes) plus a margin | The witness or its link is down | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| Clock not trusted | `audit.writer.clock.trusted` is 0 for 30 minutes | The writer's time checks do not run | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| State large | State bytes pass 1.5 MiB | No trusted clock for a long time | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| Quarantine | `audit.writer.refused` increases | Messages are kept whole and wait for a decision | [Handle quarantine](../runbooks/handle-quarantine.md) |
| Erased tenant | `audit.writer.refused` increases with the reason `erased` | A product still sends records of a tenant that left, or the list of erased tenants is wrong. Their content is not kept, so act at once ([0048](../decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)) | [Handle quarantine](../runbooks/handle-quarantine.md#a-message-of-an-erased-tenant) |
| Lost facts | `audit.emit.lost` increases | Best-effort facts failed to deliver | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| Index behind | Lag p99 is above the operator's bound | The indexer fails or is slow | [Rebuild the index](../runbooks/rebuild-the-index.md) |
| Verification failed | A scheduled `audit-writer verify` fails | An incident | [Investigate a failed verification](../runbooks/investigate-a-failed-verification.md) |

### Alerts that need no code of audit's

The metrics above are planned. The alerts of this section work without them, so an installation has them before it depends on the log. Those on the writer's log are set **before the first message is sent**, in a trial as well: a wrong setting makes every call succeed and every message land in quarantine, and nothing else shows it.

The rules are files in [deploy/alerts](../../deploy/alerts/):

- [writer-logs.vmalert.yaml](../../deploy/alerts/writer-logs.vmalert.yaml): vmalert rules for VictoriaLogs, on the writer's log.
- [seal-logs.vmalert.yaml](../../deploy/alerts/seal-logs.vmalert.yaml): vmalert rules for VictoriaLogs, on the log of [audit-seal](../../seal/README.md).
- [queue-and-writer.rules.yaml](../../deploy/alerts/queue-and-writer.rules.yaml): rules in the Prometheus format, on the metrics of the NATS exporter and of kube-state-metrics. Their unit tests are in [queue-and-writer.test.yaml](../../deploy/alerts/queue-and-writer.test.yaml), run with `promtool test rules`.

Each file says at its top what an installation sets in it.

| Alert | Condition | Source | When the source is missing | What to do |
|---|---|---|---|---|
| **A wrap is not trusted** (`AuditSealWrapUntrusted`) | The seal host logs the action `wrap.untrusted`, once or more: a wrapped key in the store did not prove its maker. Critical. | The seal host's log | Silent | Check the installation name and the recipients |
| **A message was refused** (`AuditMessageRefused`) | The writer logs `an audit message was refused and quarantined`, once or more. The line names the reason and the emitter. | The writer's log | Silent | [Handle quarantine](../runbooks/handle-quarantine.md) |
| **A message was dropped from the stream** (`AuditStreamMessageDropped`) | The NATS driver in the writer's process logs `NATS: a message the driver did not write is terminated`, once or more: no transport driver wrote it, and it is in neither the log nor the quarantine. Critical. | The writer's log | Silent | [Find who may publish on the stream](../runbooks/handle-quarantine.md#before-you-start) |
| **The lease is lost again and again** (`AuditWriterLosesLease`) | Three losses or more in an hour | The writer's log | Silent | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| **The clock is not trusted** (`AuditWriterClockNotTrusted`) | For 30 minutes or more, as the writer reports it while it handles batches | The writer's log | Silent, and silent while the writer is idle | [Writer or witness outage](../runbooks/writer-or-witness-outage.md#the-clock-is-not-trusted) |
| **The state is large** (`AuditWriterStateLarge`) | Over half of the limit | The writer's log | Silent | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| **A message of an erased tenant was refused** (`AuditErasedTenantRefused`) | The same line as `AuditMessageRefused`, with the reason `erased`. The content of the message is not kept. | The writer's log | Silent | [Handle quarantine](../runbooks/handle-quarantine.md#a-message-of-an-erased-tenant) |
| **The queue does not move** (`AuditQueueNotMoving`) | Messages wait, and for one hour none was acknowledged | NATS JetStream: the consumer's pending and unacknowledged messages and its acknowledged position | `AuditQueueMetricsAbsent` fires | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| **The stream is filling** (`AuditStreamFilling`, warning; `AuditStreamNearlyFull`, critical) | Over 70 % of the stream's byte limit for 15 minutes; over 90 % for 5 minutes. A full stream that discards new messages refuses every one, and every required call of the product fails. | NATS JetStream: the stream's bytes and byte limit, from its leader | Silent, and silent for a stream without a byte limit | [Raise the byte limit](../runbooks/writer-or-witness-outage.md#2-restore-the-part) |
| **The writer is gone** (`AuditWriterGone`) | No ready replica for 10 minutes, or nothing reports the replicas | kube-state-metrics | This alert fires | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |

An alert on the log that is silent may mean that the log is not collected. No rule can tell, because a healthy idle writer may log nothing for days. After installation, check once that the log store holds the writer's start line, `the log key`.

Two more are **proposed** and have no file:

| Alert | Condition | Source | What to do |
|---|---|---|---|
| **The queue does not move, SQS** | The oldest message is older than one hour | The queue's own metrics | [Writer or witness outage](../runbooks/writer-or-witness-outage.md) |
| **An outbox row is old** | The oldest row that is not sent is older than one hour | The product: a gauge over its own table | [Writer or witness outage](../runbooks/writer-or-witness-outage.md#a-product-with-an-outbox) |

One hour is a starting value. What matters is that a person has days, and not hours, before the 14 days of [the queue](../runbooks/writer-or-witness-outage.md#how-long-a-message-may-wait) end. Planned ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)): a second alert for a row still unsent at 10 days, and one for every refused row.

A scheduled verification is the check that the log is intact. It is a job of the installation, and it records what it checked as a security record.

## Log lines of audit-writer

Comes with the next release: what the writer says of who it lets in. The words of the message are fixed.

| Level | Message | Values | When |
|---|---|---|---|
| `INFO` | `the writer accepted the first record of a sender` | `emitter`: the sender name, `<component>@<scope>`; `project`; `scope`. Nothing of the record | The first time a running writer has stored a record of the sender: once for each sender and process. A process remembers 1,000 senders, and logs no further one |

An installer reads these lines to see whose records are accepted. A refused message has a line of its own (`AuditMessageRefused`, above). No alert selects this line.

## Log lines of audit-seal

Released: what `audit-seal` says of its recovery keys at every start ([recovery keys](../../seal/README.md#recovery-keys)). The words of `msg` are fixed, so that a rule can match them.

| Level | `msg` | Other members | When |
|---|---|---|---|
| `WARN` | `audit-seal has no recovery key: if the wrapping key is lost, no record can be opened` | | Once at a start with `--no-recovery-key`. No production host has that flag, so an installation in production alarms on it |
| `INFO` | `a recovery key is given: new data keys are wrapped for it; data keys made before do not get it` | `recipient`: the key's fingerprint, the block's recipient label. `file`: the file it came from | Once for each recovery key at a start |

A start that is refused for its recovery keys says why on standard error and exits with a failure. Planned: the metric `audit.seal.recovery.keys`.

## Released and planned

Released: the rule files in [deploy/alerts](../../deploy/alerts/), on the logs of the writer and of the seal host and on the metrics of the queue and of the workload.

Planned: the metrics of audit's own and the alerts on them. What this page says about them is a proposal.
