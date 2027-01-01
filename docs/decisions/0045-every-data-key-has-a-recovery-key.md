# 0045. Every data key has a recovery key before the first production record

Status: accepted, 2026-12-31 (the owner's decision, 2026-12-31). Partly supersedes [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md): the road not taken "Wraps for several recipients". Partly built: the seal host's setting for recovery keys, what it says at its start, and the command that prints the wrapping public key; see [Built and planned](#built-and-planned). Partly superseded by [0048](0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md): its open question about what a restore brings back is closed.

## Context

- **One key opens everything today.** Every entry is sealed under a data key of its tenant. Each data key is kept wrapped for one key alone, the seal host's wrapping key. If that key is lost, nobody can open any entry again. The log still proves that nothing was changed, but nobody can read what it says.
- **Evidence must outlive the machines and accounts that made it.** A log in production is locked for years, and its entries cannot be sealed again.
- **atoom's `seal` block can wrap a data key for several recipients.** A recipient is a P-384 public key. Its private half is not needed to make a wrap.
- **0032 refused several recipients** for another purpose: a project's key beside an environment's key, both in daily use. A recovery key is not in daily use.

## Decision

- **A seal host wraps every data key for its own wrapping key and for each recovery key that it is given.** A recovery key is a P-384 key that only agrees keys. Any one of them opens every wrap that was made for it, alone.
- **A production seal host has at least one recovery key before its first record.** A test installation, whose records may be thrown away, may run without one. A seal host without one says so at its start and in a metric.
- **audit never makes a recovery key and never holds its private half.** A person makes it, outside audit. The seal host is given the public half in its reviewed configuration, never from the store that holds the wraps.
- **Where it is kept is the installation's choice,** under two rules: it is not where the wrapping key is, and nobody has daily access to it. Two examples: a key in a cloud key service, in another account that only an emergency role may use; or a key on a hardware card that is kept offline.
- **It is guarded as strictly as the wrapping key.** Every key in the list of recipients is also trusted to make data keys.
- **It is backed up with what it needs.** A recovery key opens nothing without the wraps and the public half of the wrapping key that made them. So both are in one backup, outside the account or the machine of the seal host.
- **A restore is tried before the first production record,** with the recovery key and the backup of the wraps, on a copy, and an entry of the log is opened with the result.
- **Listing a recovery key later** leaves the older data keys without it, until each one is wrapped again.

What this does to the words of 0032: its road not taken "Wraps for several recipients" stands for a second key in daily use, and does not speak of a recovery key. The one wrapping key for each environment stands.

### How many wraps there are

The number of data keys decides what a recovery costs when a card must be touched for each one.

| Purpose | Data keys | Needed in a recovery |
|---|---|---|
| `evidence` | one for each tenant, and one for the records with no tenant. A new one comes only after 2^31 seals, or by a rotation that an operator asks for | all of them: without it the entries do not open |
| `pseudonym` | one for each tenant and month in which a record names a person | the current month and the one before, so that emitters go on. The older ones are needed only to find the old records of a person |

There is never a data key for each person ([0011](0011-evidence-encryption-and-pseudonyms.md)). A recovery may therefore open the `evidence` keys first and leave the old `pseudonym` keys for later.

### Built and planned

Built ([seal/](../../seal/README.md#recovery-keys)): the setting of the seal host for recovery keys (`audit-seal serve --recovery-key`, at most 8; a start without one needs `--no-recovery-key`), the warning of such a start, and `audit-seal wrapping-key`, which prints the public half of the wrapping key for the backup. A test opens, with the recovery key alone, a copy of the store of wraps and what was sealed under it, with software keys and in one process. The rows are REQ-AUDIT-320 to 329, 341 and 342.

Planned: the metric, the way to wrap older data keys again, the way to take the wraps out and bring new ones in, the test of a restore of an installation, and a runbook.

Open: the form of the file with the wraps, and which commands write and read it. It should come from the `seal` block, because every host of the block needs the same.

Open: how a restore keeps out what was erased. An old backup of the wraps still holds the data keys of a tenant that has left ([0011](0011-evidence-encryption-and-pseudonyms.md)), and the recovery key opens them. Proposed: a reviewed list of erased keys outside the store of wraps, which the seal host checks at every call, and a fixed end for each backup. It is decided before the first production record, and the tried restore covers it.

## Consequences

- A lost wrapping key no longer means lost evidence.
- There is one more key that can open everything. An installation that keeps it badly is weaker than one without it.
- Making a data key costs one more key agreement for each recovery key. Sealing and opening cost the same as before.
- An installation has one more step before production, and one restore to try.

## Roads not taken

- **No recovery key, and trust in the key service.** A key service does not lose keys by itself. An account can be closed, a key can be scheduled for deletion by mistake, and a machine at one site can burn.
- **Data keys sealed under a root key of the key service.** A lost root loses everything in the same way, and the data keys cannot be moved to another root.
- **A copy of the wrapping key.** A key in a key service or on a card cannot be copied. One that can be copied is a weaker key every day, for the sake of one bad day.
- **audit makes the recovery key at its first start.** The machine that must not be able to lose everything would then have held both keys.
