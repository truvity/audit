# 0024. The seal host of audit, and who creates a pseudonym key

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30).

## Context

[0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host) decides the host: `audit-seal` serves atoom's `seal` block on a socket and decides each call by the caller's uid. It says that the writer's `Seal` under `evidence` may make a missing key (`MayCreate`). For emitters it says only that they "may `Mac` under `pseudonym`".

The block makes a missing data key only when the host's rules allow it ([the seal block](https://github.com/truvity/atoom/blob/master/blocks/seal/docs/seal-block.md#the-rules)); otherwise the call is refused with the reason `create`. A pseudonym's key is the tenant's `pseudonym` key of the epoch, and a new generation is made at the start of every UTC month ([0011](0011-evidence-encryption-and-pseudonyms.md#pseudonyms)). No record names who makes it, and no caller of the host other than the emitter uses that purpose.

## Decision

- **An emitter's `Mac` under `pseudonym` may make a missing key (`MayCreate`).** The first pseudonym of a tenant, or of a tenant in a new month, makes that generation of the key. This is what session's own host of the block does.
- Nothing else in [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) or [0011](0011-evidence-encryption-and-pseudonyms.md) changes.

## Consequences

- No job or role is needed to make the keys before a month starts, and a pseudonym never fails because its key is not made yet.
- An emitter can make a `pseudonym` key for any scope and any generation it names. It cannot read the key or use it for anything but `Mac`, and the key holds no record. The cost is keys that nothing needs, in the store of the wraps.

## Roads not taken

- **No `MayCreate`; a separate role or job makes each tenant's generation ahead of time.** An emitter could not make a key. But it adds a role and a job to run, and every pseudonym fails when the job is late.
- **`MayCreate` only for the current UTC month and the next.** It bounds what an emitter can make. But it puts a clock rule into the host that the records do not state, and an emitter whose clock is off near the end of a month is refused.
