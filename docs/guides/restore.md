# Restore

What you can restore after a loss today, what you cannot, and what to do until the rest is built.

## What you can restore today

- **The log.** It is a set of files in your bucket. A copy of the files verifies wherever it is ([verify a log](../runbooks/verify-a-log.md)), so you can keep a second copy and check it.
- **The writer's state.** It is one object and a few segment objects in the bucket. If a segment is damaged, restore that object from the bucket's version history ([writer outage](../runbooks/writer-or-witness-outage.md)). No tool rebuilds a segment from the log.
- **The configuration documents.** They are in your version control.
- **The queue's messages** are not a backup. A message waits at most 14 days. A product that keeps its own rows can send them again ([outbox](../runbooks/writer-or-witness-outage.md#a-product-with-an-outbox)).

## What you cannot restore

**The store of wrapped keys cannot be backed up and restored with audit.** Taking the wrapped keys out and bringing them back is **planned**, with its runbook and a test of a restore. Without the store, no record can be opened, also with a recovery key. The log still verifies.

The wrapping key and the log key are in AWS KMS. If they are deleted, audit cannot bring them back. Without the log key, no new checkpoint can be signed.

No released command opens a record with a recovery key ([keys and recovery](keys-and-recovery.md)). There is no search and no index to rebuild.

## What to do until then

- **Keep no production records in audit yet.**
- Give the seal host a [recovery key](keys-and-recovery.md) before the first record, and keep its private half safe.
- Keep the public half of the wrapping key (`audit-seal wrapping-key`) outside the account of the seal host.
- Protect the DynamoDB table from deletion, and switch on its backups. audit has not tested a restore from them.
- Protect the KMS keys from deletion: use the longest waiting time that AWS KMS allows.
- Keep one [checkpoint](../runbooks/verify-a-log.md#keep-a-checkpoint-for-the-next-run) outside the bucket after each good verification, so that a restored or changed log is noticed.
