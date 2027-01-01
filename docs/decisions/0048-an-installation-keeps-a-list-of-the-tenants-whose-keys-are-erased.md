# 0048. An installation keeps a list of the tenants whose keys are erased

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Partly supersedes [0045](0045-every-data-key-has-a-recovery-key.md): its open question about what a restore brings back is closed. Partly supersedes [0015](0015-configuration-kinds.md): there is a fifth kind, `AuditErasure`. Built in part: the kind, the refusals of the seal host and the writer, and `render --previous` are built; the caller that erases, the purge, the runbook of an exit and a tried restore are not (see [Built and planned](#built-and-planned)).

## Context

- **When a tenant leaves, its keys go** ([0011](0011-evidence-encryption-and-pseudonyms.md#a-tenants-exit)): the `pseudonym` keys at once, the `evidence` keys when the evidence retention ends. The entries stay in the log, and nobody can read them any more.
- **The keys are erased by deleting their wraps, and a wrap can come back.** Every backup of the store of wraps still holds the wraps of a tenant that left after it was taken. A restore puts them back, and the recovery key of 0045 opens them.
- **A key can also be made anew.** The seal host makes a missing key at the first `Seal` or `Mac` for a tenant. One late message of an erased tenant would give it a new key, and nobody would notice.
- So the store of wraps cannot say whose keys are erased. Something outside it must.

## Decision

**The reviewed configuration of an installation holds the list of its erased tenants, and the seal host checks it at every call.**

- **The list is a configuration kind, `AuditErasure`,** one document for each installation ([config kinds](../reference/config-kinds.md#auditerasure)). It names each tenant that left, and which of its keys are erased: `pseudonym` first, `evidence` later. It holds tenant ids and days, and no names of people or companies.
- **The seal host refuses every call under an erased key,** with the reason `erased`, whatever the store of wraps holds. It opens no key and makes none.
- **The seal host does not start without the list.** An installation that nobody has left has a list with no tenants. While the host runs it follows the list. When a later document is refused or its source does not answer, the list in force stays.
- **The list holds from the moment it is in force,** whatever day it names. The day is for the reader of the document.
- **A line is never taken back.** A running host refuses a document that lacks a line of the one before. A host that starts has nothing to compare with, so the review of a change must compare too: `audit-config render --previous` does it.
- **An id that was erased is never given to another tenant.**

### The order of an exit

1. The product stops sending records of the tenant.
2. The tenant is added to the list, and the list is published. From here its keys are dead.
3. The wraps are deleted from the store.

A restore of the wraps ends with step 3 again, for every line of the list.

**A backup of the wraps has a fixed, short end.** Until then a copy of the erased wraps exists, and only the list keeps it shut. Proposed: 35 days.

### `Erase` is allowed for listed keys only

Today the seal host refuses `Erase` for every caller. When step 3 gets a caller of its own, it may erase the keys of a tenant and a purpose **that are on the list**, and nothing else.

This also covers a call with a missing field. The `seal` block reads an `Erase` with no purpose as "every purpose", and one with no tenant as "the keys of the installation itself". The first would touch a purpose that is not listed, and the second a tenant that can never be listed. Both are refused as a whole.

### A late message of an erased tenant

- **The writer refuses it with the reason `erased`, and goes on.** It cannot be sealed, and it must not stop the log for the other tenants of the project.
- **Its content is not kept.** The report in the quarantine holds the digest, the size, the id and the reason, and says `"content": "erased"`. The seal entry of the batch counts it, as for any refusal.
- The writer asks the seal host and reads no list. It remembers the answer until it is started again.
- **An emitter that must name a person of such a tenant fails to do so,** as it does when the seal host refuses it for any other reason.

Note (2027-01-01): the writer knows the tenant of a refused message from its record. It reads a record that does not parse as one (a duplicate key, a float, a break in the JSON) as far as the JSON goes. When no tenant can be read (an envelope that does not split, a break before `metadata.tenant_uid`), or the record names two different tenants there, the message is sealed under the scope's own key, which is never erased.

### Built and planned

Built with this record: the kind and its checks, the seal host's refusal, the writer's refusal, and `--previous`. Planned: the caller that erases, the purge of the index and of the reader by the same list, the runbook of an exit, and a restore that is tried with an erased tenant.

## Consequences

- A restore of an old backup no longer brings back a tenant that left.
- **A wrong line destroys evidence.** While a live tenant is listed for `evidence`, every new record of it is refused and its content is gone for good. So the write permission of this document is the owner's alone, a change needs two approvals, and every refusal with the reason `erased` raises an alert. An error that is found before step 3 loses only the records that came in between, but taking the line back then needs a start of the seal hosts with the corrected list, and then of the writers, on the owner's decision.
- **Somebody who may write the list can stop the log of a tenant,** and can make an erased key usable again if its wrap still exists. The first is loud. The second needs the write permission, a restart and a copy of the wrap together.
- The seal host needs one more thing at its start: a directory with the document, or the right to read it from AppConfig.
- The list grows by one line for each tenant that leaves, and is never cleaned. A document may hold 3 MiB, which is about 20,000 tenants with ids as long as a UUID.

## Roads not taken

- **A mark in the store of wraps in place of the wrap.** A restore of the store takes the mark away together with everything else.
- **Trust in the end of the backups alone.** It is simple, but until that end every restore brings the tenants back, and nobody would see it.
- **The list in the writer only.** The keys are at the seal host, and the reader and the emitters reach them without the writer.
- **Late messages sealed under the installation's own key.** They would then stay readable for years, after the tenant was told that its data is gone.
- **Late messages dropped without a trace.** A product that still sends for a tenant that left has a fault, and a wrong line in the list must be seen in the first minute.
- **A new wrapping key at each exit,** so that old wraps open no more. Every other wrap would have to be made again each time.
