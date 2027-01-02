# Handle quarantine

## Purpose

Find out why the writer refused messages, keep them safe, and fix the cause so that new messages are accepted.

## Preconditions

- Read access to the project's bucket, including `quarantine/`.
- Opening the message itself is planned: no command opens a quarantined message today. It is sealed under the `evidence` key of the tenant that its record names.
- The writer's log, and the seal entries of the log ([log layout](../reference/log-layout.md)).

## Before you start

- **A message that no transport driver wrote is not here.** The NATS driver ends it before the writer sees it and logs `NATS: a message the driver did not write is terminated` (alert `AuditStreamMessageDropped`), so it is in neither the log nor the quarantine: find who may publish on the stream.
- **A quarantined message is kept whole,** once, as `quarantine/<sha384>` in the project's bucket. Delivering it again keeps it once. Nothing is lost, and nothing is in the log. The one exception is the reason `erased` ([below](#a-message-of-an-erased-tenant)).
- **A message of more than 1 MiB is kept in parts.** One seal holds at most 1 MiB, so the writer seals such a message in parts of 1 MiB and writes each part's envelope to `quarantine/parts/<sha384>/<n>`. Its report at `quarantine/<sha384>` has no `sealed` member: its `parts` member lists the parts in order, each with `n`, `size` and `sha384`. Part `n` opens at the address of the message followed by `/<n>`. Joined in order, the parts are the message, and their size and SHA-384 are the report's `size` and `sha384`.
- **A refusal never blocks the log.** The writer acknowledges the message and carries on. The seal entry of the batch says how many it refused and why (`refused_by`).
- **No tool re-emits a quarantined message yet.** This runbook finds, keeps and explains. It does not send the message again.
- **A batch that refused messages is sealed even when it took none,** so the seal entry is the signed trace that the refusal happened.

## The reasons

For `schema`, the report's `path` holds only names that the action's schema declares under `properties` and positions in lists; a name that the schema leaves free is shown as `*` and ends the path, and a path that cannot be told is `record`.

| Reason | Cause | Fix |
|---|---|---|
| `stale` | The message's time, or its id's time, is more than 14 days behind the writer's clock. A spool that was down longer than the window delivers such messages. | Re-emit is the operator's work, and no tool does it. Keep the message. Decide whether the event matters, and if so record it again by the product's own means. |
| `future` | More than an hour ahead of the clock. An emitter's clock is wrong, or the writer's is. | Fix the clock. See [Writer or witness outage](writer-or-witness-outage.md#the-clock-is-not-trusted). |
| `canonical` | The payload is not a message of an emitter: it is not the canonical bytes of a record | Find the emitter and its release. A bug is the product's. |
| `schema` | A required field is missing or has another type, the record does not validate against the schema of its action, its id's time is more than two minutes from its record's, or it times out of validation three times | The same. |
| `bound` | The record is larger than the writer takes (16 KiB) | The same. |
| `boundary` | The record's `metadata.log_name` is another scope than the log's | Send the emitter to the writer of its scope, or correct its scope. |
| `product` | The record's `metadata.product.name` is not the project's | Send the emitter to the writer of its project, or correct the product's name. |
| `tenant` | `metadata.tenant_uid` is not a tenant id | A bug of the product: correct what it passes as the tenant. |
| `usage` | A usage event of the message fails its checks, or the `AuditLog` declares no usage log. The whole message is refused, its record too. | Correct the event, the meters of the catalogue or the `AuditLog`. The report's `path` names the member. |
| `action` | The catalogue lacks the record's action | Publish the catalogue with the action before its emitters run. A field the catalogue does not know yet is refused as `schema`, with the same fix. |
| `release` | The record's `metadata.product.version` is not a semantic version. A release newer than the catalogue's is not refused. | Find the emitter. A bug is the product's. |
| `emitter` | The component and scope in the record are not the emitter that the transport names. **All messages of that emitter are refused**, although every call of the product succeeded. A record of a verified workload caller is refused the same way when its emitter is not listed to write one (`--workload-emitters`). | Give the emitter and the transport's driver (`--emitter`) the same name. For a workload caller, list the emitter. |
| `erased` | The tenant is on the installation's list of erased tenants, so nothing of it can be sealed | [Below](#a-message-of-an-erased-tenant). Act at once: the content of these messages is not kept. |

### A message of an erased tenant

The keys of a tenant that left are erased, and the `AuditErasure` document says so ([a customer leaves](../guides/a-customer-leaves.md)). The report at `quarantine/<sha384>` then has neither `sealed` nor `parts`. It says `"content": "erased"`, and holds the digest, the size, the id and the reason. A message that was refused for another reason and belongs to such a tenant is kept in the same way.

1. **Read the tenant** in the report, and find its line in the reviewed `AuditErasure` document.
2. **The tenant has left:** the product still sends records of it. Tell the owner of the product to stop. Nothing else is needed.
3. **The tenant has not left:** the list is wrong, and each new record of the tenant is lost. Stop the product's emitters or the writer, so that the messages wait in the stream, and call the owner of the installation. Delete no wraps. A running seal host never takes a line back, so the owner decides on a corrected list, a start of the seal hosts with it, and then a start of the writers, which remember the refusal.

## Steps

1. **See that it happened and how many.** In the writer's log, look for `an audit message was refused and quarantined`. Each line holds the `reason`, the `path`, the `emitter`, the message id (`uid`) and the `sha384`. A batch that refused messages also logs `an audit batch refused messages` with the counts by reason. The metric `audit.writer.refused` is planned. Verify: you know the reasons and the counts.

2. **List the quarantine.**

   ```
   aws s3api list-objects-v2 --bucket BUCKET --prefix quarantine/ --delimiter /
   ```

   Expected: one object per distinct message, and `quarantine/parts/` as a common prefix if any message was over 1 MiB. Verify: the count of objects is the number of distinct refused messages.

3. **Read the report of a message.** It is a JSON object. It holds the record only sealed (encrypted), if at all.

   ```
   aws s3 cp s3://BUCKET/quarantine/SHA384 - 
   ```

   Expected: `reason`, `path`, `emitter`, `uid`, `sha384`, `size`, `at`, the `tenant` when known, and one of `sealed`, `parts` or `content`. Verify: you can name the emitter. To find the release of the product that sent it, use your deployment records: the report does not hold it. Opening the sealed message is planned.

4. **Fix the cause** in the table above. For an `action` refusal, or a `schema` refusal of a new field, publish the catalogue, restart the writer (it reads its documents at the start), and confirm that new messages of that release are accepted.

5. **Keep the evidence.** The quarantined objects stay. They stay as long as the bucket's retention and lifecycle rules keep them. If a matter needs them longer, place a hold ([Place and release a legal hold](legal-hold.md)).

## Afterwards

- Tell the owner of the emitting product which action, release and reason, and how many messages.
- The quarantine of a tenant that left stays sealed under its `evidence` key, like the rest of its records. Deleting that key is planned.
- **Planned:** a tool that sends a quarantined message again. Until it exists, a message that must be in the log is written again by the product with a new record that says what happened and when.
