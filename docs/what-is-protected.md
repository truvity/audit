# What is protected and what is not

This page says who could change or read a log, and who would notice. It is the short form of the [threat model](reference/threat-model.md).

## Who could change the log

| Who | What they can do | Who notices |
|---|---|---|
| Somebody who changes stored files and does not have the signing key | Change, add or remove files | Anyone who runs [`audit-writer verify`](reference/audit-verify.md) on a copy: a changed entry, or one that is missing from the middle, is refused |
| Somebody who puts the whole store back to an older state | The log is shorter, and still signed | Only a person who [kept a checkpoint](runbooks/verify-a-log.md#keep-a-checkpoint-for-the-next-run) from an earlier run |
| Somebody who holds the signing key, or controls the writer that asks for signatures | Have another history signed, and show different people different logs | Only a person with an earlier checkpoint, as far as they saw the log. A witness outside the installation is planned |
| Somebody who runs both the key host (`audit-seal`) and the store | Rewrite and sign | audit does not claim to detect this. The planned witness is the answer |
| A product that is taken over | Send false records in its own name | audit cannot know that a record is false. The record stays in the log |
| Somebody who can delete files in the store | Remove the log or a part of it | A check of a copy finds a missing part. It cannot bring the part back |

The writer never replaces a stored entry, and has no delete call. Protection against others who write to the bucket comes from your storage, for example from an object lock. audit does not check that lock yet.

## Who could read the records

- **The details of a stored record are encrypted** (audit says "sealed"), with a key for each customer.
- **Some facts are not encrypted, by design:** the kind of action, the customer, the type of actor, the time, the outcome, ids and sizes.
- **The queue and the writer see a record before it is encrypted.** A person's name is replaced by a pseudonym before the record leaves the product. A pseudonym links the records of one person within one month.
- **The writer cannot decrypt.** `audit-seal` refuses it every request to decrypt.
- **A recovery key** opens every data key that was wrapped (encrypted) for it. Keep its private half away from audit, with no daily access to it.

## What can be lost

- **The wrapping key.** If it is lost and there is no recovery key, no record can be decrypted. The wrapped data keys themselves cannot yet be backed up and restored.
- **A best-effort security record,** when the queue is full. The loss is counted. A process that exits can take a count that it did not report yet.

## What `ok` does not tell

`audit-writer verify` says `ok` when the copy is consistent and signed with the key you gave. It does not tell:

- **That the copy is the newest state.** A log that was cut back to an older checkpoint passes, because that state was signed too.
- **That every older file is there and unchanged.** The check reads the files that the newest checkpoint needs.
- **That a record can be decrypted.** The check decrypts nothing.
- **That every action was reported.**

Take the public key of the log from somewhere other than the bucket. Otherwise whoever writes the bucket could give you a log and a key that agree with each other.
