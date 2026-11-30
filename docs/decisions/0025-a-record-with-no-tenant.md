# 0025. A record with no tenant: no tenant in its entry, sealed under the scope's own evidence key

Status: accepted, 2026-11-30 (the maintainer's decision on the move of the writer, 2026-11-30). Partly supersedes [0011](0011-evidence-encryption-and-pseudonyms.md) and [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md).

## Context

- **A record may name no tenant.** A fact about the machine plane, a start or a key of the scope concerns nobody's tenant, and the action table says where a record may name none ([the catalogue](../reference/action-table-and-catalogue.md#the-table)). It belongs to the scope's own tenant, the operator's ([0003](0003-the-neutral-model.md), [0011](0011-evidence-encryption-and-pseudonyms.md)).
- **sluis's writer gave such a record a tenant.** It read the default tenant of sluis's `Boundary` document, sealed the record under that tenant's `evidence` key, and wrote the tenant's id into the entry's clear envelope as `metadata.tenant_uid`. Its quarantine report named that tenant too. So every entry of a sluis log names a tenant, and sluis's Rust indexer refuses an entry that names none.
- **audit's writer has no default tenant.** [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) took it away: `AuditLog` carries no default tenant, and a record that names none is sealed under the scope's own evidence key, the seal scope that is empty. 0020 did not say what the entry and the quarantine report then hold, or which address the seal is bound to, and it said that a log written by sluis's writer and one written by audit's "are the same objects".
- **The writer as moved** writes no tenant for such a record ([writer/](../../writer/README.md)). The maintainer decided on 2026-11-30 to keep that and to write it down here.

## Decision

For a record that names no tenant (no `metadata.tenant_uid`):

- **Its entry carries no `metadata.tenant_uid`.** The clear envelope is a projection of the record ([0011](0011-evidence-encryption-and-pseudonyms.md)), and the record names no tenant, so the envelope names none. Every other member of the envelope is as for any record.
- **Its quarantine report carries no `tenant`.** A refused message whose record names no tenant, or whose record cannot be read, is reported without one.
- **It is sealed under the scope's own `evidence` key:** the seal scope is the empty string.
- **The seal address is `[scope, "-", kind, id]`.** The address of every seal is the scope's name, the tenant or `-` when there is none, the kind (`audit-entry` for an entry, `audit-quarantine` for a quarantined message) and the id (`<project>/<kind>/<log>/<record id>`, or `<project>/quarantine/<log>/<SHA-384>`). These are the parts of the address of sluis's key service, so an entry that names a tenant is bound as sluis's writer bound it.

A record that names a tenant is unchanged: its entry, its report, its seal scope and its address are what sluis's writer wrote.

### How it is indexed and read

This part is no new choice. It follows from the records that stand: a record that concerns no tenant belongs to the scope's own tenant, the operator's ([0003](0003-the-neutral-model.md), [0011](0011-evidence-encryption-and-pseudonyms.md)), and a reader serves a call only under a grant for the tenants it names ([0013](0013-access.md)).

- **The indexer files an entry that names no tenant under the scope's own tenant.** The missing `metadata.tenant_uid` is how the entry says so, and the scope's own evidence key, the seal scope `""`, is the key that opens it.
- **Only a grant on the scope's own tenant reads it.** A tenant's grant never does, so a tenant never sees the operator's records, whatever the tenant is called.

### sluis's switch: two kinds, one source

The maintainer's decision of 2026-11-30, "two kinds, one source". A sluis that switches to audit's writer publishes audit's `AuditLog` for the writer, rendered from the same source as sluis's own kind, with a check that the two agree. It does so until audit's reader replaces sluis's (step 3 of [the plan](../plan.md)).

### What this record overtakes

- **In 0011,** the line "The envelope uses OCSF field names: `metadata.uid`, `time`, `metadata.tenant_uid`, ..." now reads, for a record that names no tenant, without `metadata.tenant_uid`. "A record that concerns no tenant belongs to the scope's own tenant and is sealed under its `evidence` key" stands: the scope's own key is the seal scope that is empty.
- **In 0020,** "a log written by sluis's writer and one written by audit's are the same objects" and "the seal addresses are the same" now hold for the records that name a tenant. The entries of the records that name none differ: no tenant in the envelope, the scope's own key, `-` in the address.
- **0020's switch of sluis gains two conditions.** sluis switches only when its indexer and its reader accept an entry that names no tenant, file it under the scope's own tenant and open it under the scope's own key at `[scope, "-", kind, id]`. It must also publish audit's `AuditLog` from the same source as its own kind, with the check that they agree (above). Both are sluis's changes, made before it runs audit's writer.

## Consequences

- An entry says plainly that its record named no tenant. No reader takes the operator's tenant for a tenant the record named.
- A log that sluis began and audit's writer continues holds both forms: the older entries of tenantless records name sluis's default tenant, and the newer ones name none. A verifier is not affected: the leaf is the hash of the entry, whatever it holds.
- sluis's indexer and reader must accept the new form before sluis switches. Until then they refuse it, and the go-writer fixture that audit makes for sluis's interoperability test holds such entries.
- The indexer and the reader that move here (plan step 3) read both forms.

## Roads not taken

- **A default tenant in `AuditLog`,** as sluis's `Boundary` had. The bytes would stay sluis's, but a deployment would have to name a tenant that the records never named, and an entry would claim a tenant for a record that has none. 0020 had already taken the default tenant away.
- **`metadata.tenant_uid` of `-` or an empty string in the envelope.** The envelope would no longer be a projection of the record, and a reader would have to know one more word that means "none".
- **The scope's name as the tenant of the seal.** A scope and a tenant are different things ([0003](0003-the-neutral-model.md)), and a tenant could share the scope's name.
