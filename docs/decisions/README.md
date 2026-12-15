# Decision records

These records are the design of audit. Each one stands alone: Status and date, Context, Decision, Consequences, Roads not taken. They are written in reading order, one subject each.

## The rule: a clean rewrite once, then append-only

The records 0001 to 0016 are **the first set**. They were written as one clean rewrite, from the design that grew inside sluis and from the archived audit-v1. Nothing in them is an amendment of an earlier text, and none has a history in this repository, because this repository began with them.

**From this set on, records are append-only.** An accepted record is not rewritten. To change a decision, write a new record with the next number that supersedes the old one, and move the old record to `archive/` with a pointer to its successor. A typo or a broken link may be fixed in place. A record that a later one supersedes only in part stays where it is, and its Status line changes (see [Status values](#status-values)). The same rule is in [CONTRIBUTING.md](../../CONTRIBUTING.md) and [AGENTS.md](../../AGENTS.md).

## Status values

The Status line of a record is one of:

- `accepted, <date>`
- `accepted, <date>. Partly superseded by [NNNN](NNNN-slug.md): <what changed>`: a later record changed one part of it. The record stays in place and is otherwise unchanged. The successor says in its own text which words it overtakes.
- `superseded by [NNNN](NNNN-slug.md)`: the whole record is replaced. It moves to `archive/`.

The successor of a partly superseded record has a Status line that says `Partly supersedes [NNNN](NNNN-slug.md)`.

## The records

| No. | Record | Decides |
|---|---|---|
| [0001](0001-purpose-scope-and-neighbours.md) | Purpose, scope and neighbours | What audit is and is not, and how it relates to atoom, sluis and session |
| [0002](0002-pieces-and-holders.md) | The pieces, the transport and who holds what | Emitter, writer, witness, indexer, reader. One audit per scope, a project per emitting unit. The transport and its drivers. |
| [0003](0003-the-neutral-model.md) | The neutral model | Scope, project, log kind, log, tenant, product, component |
| [0004](0004-the-record-format.md) | The record format | OCSF, RFC 8785, integer bounds, the product object, the catalogue |
| [0005](0005-the-security-class.md) | The security class | Three ways to emit, counted loss, no blocking it does not need |
| [0006](0006-the-usage-class.md) | The usage class | Never dropped, idempotency key, CloudEvents, one call two logs |
| [0007](0007-meters.md) | Meters | Name, unit, kind, outcomes, immutability, the time of an event |
| [0008](0008-the-log.md) | The log | tlog-tiles, the fence, checkpoints, sealing, the writer's state, duplicates |
| [0009](0009-witnesses-and-verification.md) | Witnesses and verification | Cosignatures, what a verifier checks, what a chain proves |
| [0010](0010-lock-modes-retention-and-compliance-floors.md) | Lock modes, retention and compliance floors | Locks, retention, legal holds, tiers, profiles |
| [0011](0011-evidence-encryption-and-pseudonyms.md) | Evidence encryption and pseudonyms | Through atoom's `seal` block; crypto-shredding |
| [0012](0012-search-and-the-reader-api.md) | Search and the reader API | The index, its drivers, the reader's calls |
| [0013](0013-access.md) | Access | Cedar as a library with audit's own schema, two checks |
| [0014](0014-the-front-the-console-page-and-audit-verify.md) | The front, the console page and `audit verify` | What audit owns at the edge |
| [0015](0015-configuration-kinds.md) | Configuration kinds | AuditLog, AuditWitnesses, AuditCatalogue, Meter, through atoom's `state` registry |
| [0016](0016-distribution-and-the-lambda-shape.md) | Distribution and the Lambda shape | Forms per piece, every function behind the Web Adapter |
| [0017](0017-the-organisation-of-a-usage-record-is-optional.md) | The organisation of a usage record is optional | A usage record carries the customer and the product, and the organisation when the emitter knows it. Partly supersedes 0006. |
| [0018](0018-the-pseudonym-domain-label-is-the-products.md) | The pseudonym domain label is the product's | The label is product configuration with no default; sluis keeps `sluis-pseudonym-v1`; revisit when a second product names people. Partly supersedes 0011. |
| [0019](0019-floors-are-a-declared-switch.md) | The floors are a declared switch | Each log declares `floors: enforce \| report`, `enforce` when absent; no scope or installation name is a switch. Partly supersedes 0010 and 0006. |
| [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) | The writer moves here first and reads NATS JetStream | The writer leaves sluis before usage: a Go service in its own image, `transport/nats` and `blob/s3` in the process, two replicas with one active by a lease and fenced by its epoch, documents through the source port until B7, audit's own `seal` host; mimic's action table. Partly supersedes 0008, 0011 and 0015. |
| [0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md) | The identifiers of a usage event are `customer_id`, `product_id` and `organization_id` | The member names of `data`: `customer_id` and `product_id` required, `organization_id` optional (absent valid, empty refused); `_id` like `request_id`, the US spelling in the name. Partly supersedes 0006 and 0017. |
| [0022](0022-the-usage-envelope.md) | The usage envelope | A message with usage events: `0x01`, then the record and a count of events, each frame behind a 4-byte big-endian length; 1 to 64 events, each frame within 16 KiB, no trailing bytes. A message without usage stays the bare record. Signed amounts for counts and gauges, `subject` the tenant by default, `source` the component alone. |
| [0023](0023-the-fields-of-the-configuration-kinds.md) | The fields of the configuration kinds | The fields, words and JSON form of `AuditLog`, `AuditWitnesses`, `AuditCatalogue` and `Meter`: a log's `id` and `origin`, the lock mode once on the bucket, the item `default` with `project`, `retention_days`, tiers in days, the action names until the table's generator moves. Partly supersedes 0015. |
| [0024](0024-the-seal-host-of-audit-and-who-creates-a-pseudonym-key.md) | The seal host of audit, and who creates a pseudonym key | An emitter's `Mac` under `pseudonym` in `audit-seal` may make a missing key (`MayCreate`), so a new tenant or month needs no other actor. |

| [0025](0025-a-record-with-no-tenant.md) | A record with no tenant | Its entry carries no `metadata.tenant_uid` and its quarantine report no `tenant`; it is sealed under the scope's own `evidence` key (seal scope `""`) at `[scope, "-", kind, id]`. The indexer files it under the scope's own tenant, and only a grant on that tenant reads it. sluis switches writers only when its indexer reads such an entry, and it publishes audit's `AuditLog` from the same source as its own kind. Partly supersedes 0011 and 0020. |
| [0026](0026-the-writers-batch-bound-and-the-ack-wait.md) | The writer's batch bound and the ack wait | A batch is budgeted 30 s (the 5 s window and 25 s to validate, seal, sign and write); the writer refuses a JetStream consumer whose ack wait is 30 s or less; deployments use 60 s. |
| [0027](0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md) | The writer's publisher pins file reuses sluis's `publishers` block | `--publisher-pins` holds sluis's `publishers` block exactly, as plain JSON: `kid`, `public_key` (PEM, EC P-384), `spki_sha384` (checked), `co_signs`. A file that group or others can write is refused. One publisher list serves sluis's documents and audit's. |
| [0028](0028-the-catalogue-names-the-meters-of-each-action.md) | The catalogue names the meters of each action | `AuditCatalogue` gains `action_meters`, `{action, meters}` for each metered action, by meter name; the unit, kind and retirement stay the `Meter` document's; the loader checks the form, the writer checks a message against the `Meter` documents; the table's generator fills it later. Partly supersedes 0023. |
| [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md) | The writer writes the usage log first, and holds what a crash split | A batch writes the usage log, then the audit log, then one put of the state; a start adopts both logs, and a usage event adopted without its record is held in `usage_held` so that its repeat stores the record and not the event again; the usage log is sealed only for a batch with usage, its seal entry counts the usage entries; the usage entry's envelope. Partly supersedes 0008. |
| [0030](0030-a-held-usage-event-whose-message-is-refused-is-voided.md) | A held usage event whose message is refused is voided | The usage log's seal entry lists the held events of a message refused when it comes again in `void`, and every reader subtracts them; a start that adopts a record clears its held events; the lease is checked between the two logs; a usage identifier with an `@` between two parts or a pseudonym anywhere is refused. Partly supersedes 0029. |
| [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) | On Kubernetes, `audit-seal` is a pod of its own, and the writer reaches it over TLS with a projected ServiceAccount token | Two Deployments and two ServiceAccounts per project (Pod Identity on EKS, IRSA on bare metal); the caller's role from a projected token (audience `audit-seal.<project>`) verified against the cluster's key set, over TLS with a certificate from the cluster's issuer; `--caller sa:<ns>/<name>=ROLE` with exactly one writer identity; two seal replicas behind a Service; atoom builds the network mode (its B16) and audit uses it. Boards keep the socket. `audit-seal` and `audit-writer` built on atoom 0.13.0; the chart planned ([plan](../plan.md)). Partly supersedes 0020. |
| [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md) | An installation pins a config publisher and an owner co-signing key, and the seal hosts of an environment share one wrapping key | Each cloud installation pins a KMS P-384 config publisher for each environment and an owner co-signing key that only the owner may use; the writer's pins carry the co-signer with `co_signs: [AuditLog]`; boards pin an owner publisher card. The owner signs now with `audit-config` (planned); a delivery pipeline's `config-publish` step or sluis's signing API automates the config publisher later, never the co-signer. Every project's seal hosts in an environment share one KMS wrapping key (`--kms-key wrapping=`), each project keeps its own store of wraps, and `--installation` names the project. Partly supersedes 0027 and 0031. |
| [0033](0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md) | The writer republishes accepted usage on a consumption stream | After a message is stored, each usage event goes in clear to `<ns>.usage.<product>` with its event id as the message id; the writer keeps the ids that still owe a publication in its state and acknowledges only after the publish; the stream is never invoice truth, and it is off by default. Partly supersedes 0029. |
| [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) | A product may supply the message id, and quota admission is not audit's | A call may carry the message id (a UUIDv7 within two minutes of its record) so that a retry stores one fact; a product whose effect cannot be undone builds the message at the time of the action, stores the bytes in an outbox row, and its relay sends them later unchanged with the same id (`SendMessage`), until the writer's 14 days; a product's quota admission is truvity/quota's. Partly supersedes 0001 and 0006. Its words that sluis checks its own operations are withdrawn (note in the record, 2026-12-11). |
| [0035](0035-the-message-id-is-made-when-the-message-is-built.md) | The message id is made when the message is built | The required call makes the id when the operation begins; an outbox makes it at the action the message records, in the outbox transaction, never at an earlier reservation or attempt, whose id may travel as `data.request_id`. No behaviour changes. Partly supersedes 0034. |
| [0036](0036-release-tags-are-cut-by-the-release-bot.md) | Release tags are cut by the release bot, annotated and unsigned | From 0.25.2 the bot cuts the root tag when `chore: release vX.Y.Z` merges, the release workflow tags the four Go libraries, the heading is `## vX.Y.Z`, a release pull request fails loudly when the bot is not switched on, and the tag by hand stays as break-glass |
| [0037](0037-one-shared-audit-installation-for-each-vendor-and-customer.md) | One shared audit installation for each vendor and customer | Each project keeps its writer and archive. One indexer, one PostgreSQL index rebuilt by `audit reindex`, and one search API for each vendor and customer pair, apart from the products. Accepted, 2026-12-15 (maintainer decision); all thirteen questions decided. Partly supersedes 0002 and 0012. |
| [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) | A seal host accepts workload tokens from a configured list of issuers | A list of issuers, each with its own subject list of canonical workload names and only the seal host's own audience. A verified caller is recorded by name in clear (`actor.user.uid`, type 4), with the issuer in an optional member. Partly supersedes 0031, 0002 and 0013. The owner answered its four questions as recommended: a closed list of algorithms in each entry; the key set refreshed on a period and on an unknown `kid` at most once in a window; a clock skew of 60 s by default, which an entry may lower and never raise above 5 minutes; type 4 kept. |
| [0039](0039-the-receiving-gate-records-the-verified-caller.md) | The receiving gate records the verified caller | With cloud-issued tokens there is no issuer of ours to record a mint, so the gate that accepts the token records the issuer, the canonical name, the audience and the `jti`. The gate's owners answered its five questions as recommended: 6003 API Activity; one gate project for each scope; one record for each (caller, issuer, audience) in a 300 s window, flushed on a graceful shutdown, plus every refusal; every refusal with a closed reason, best effort, a cap for each source if a flood threatens the log; the security log, kept no shorter than the gated services' logs. |
| [0040](0040-the-emitter-is-a-block.md) | The emitter is a block | The emitter's calls as the Connect service `audit.emitter.v1alpha1.EmitterService` with a kit, for a process that is not in Go that reaches a Go process on a UNIX socket; the event mirrors `emitter.Event` and adds no meaning; refusals pass through; the caller is the socket guard's; the action table has a file form and a loader. Partly supersedes 0002. The maintainer decided as recommended: the block stays in the `emitter` module and ships in `emitter/v0.26.0`, `BuildMessage` is in, each product makes its own clients, a sidecar uses `AllowAll` behind the guard. Open: the pseudonym key host, the table file's source. |

## Records changed by a later record

| Record | Changed by | What changed |
|---|---|---|
| [0006](0006-the-usage-class.md) The usage class | [0017](0017-the-organisation-of-a-usage-record-is-optional.md) | The organisation is optional in a usage record. The customer and the product stay required. |
| [0006](0006-the-usage-class.md) The usage class | [0019](0019-floors-are-a-declared-switch.md) | A log's retention has no default anywhere ("in production" is gone). |
| [0006](0006-the-usage-class.md) The usage class | [0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md) | The open question on the names of the identifiers is decided: `customer_id`, `product_id` and `organization_id`. |
| [0017](0017-the-organisation-of-a-usage-record-is-optional.md) The organisation of a usage record is optional | [0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md) | The open question on the member names is decided: `customer_id`, `product_id` and `organization_id`. |
| [0008](0008-the-log.md) The log | [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) | A writer under a lease writes one log per project, one replica at a time, with one log key per log; the blob is still the fence. |
| [0010](0010-lock-modes-retention-and-compliance-floors.md) Lock modes, retention and compliance floors | [0019](0019-floors-are-a-declared-switch.md) | The floors apply by a log's declared `floors`, `enforce` (refuse) or `report` (warn), `enforce` when absent; "in a production scope" is gone. |
| [0011](0011-evidence-encryption-and-pseudonyms.md) Evidence encryption and pseudonyms | [0018](0018-the-pseudonym-domain-label-is-the-products.md) | The open point on the domain label is decided: per product, configured by the product, no default. |
| [0011](0011-evidence-encryption-and-pseudonyms.md) Evidence encryption and pseudonyms | [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) | The open point on the host of `seal` for audit alone is decided: audit ships `audit-seal`, beside each writer instance. |
| [0011](0011-evidence-encryption-and-pseudonyms.md) Evidence encryption and pseudonyms | [0025](0025-a-record-with-no-tenant.md) | The envelope of a record that names no tenant has no `metadata.tenant_uid`. |
| [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) The writer moves here first and reads NATS JetStream | [0025](0025-a-record-with-no-tenant.md) | "The same objects" and "the same seal addresses" hold for records that name a tenant; sluis's switch also needs its indexer to read an entry that names none. |
| [0015](0015-configuration-kinds.md) Configuration kinds | [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) | Until a host runs the `state` block, the pieces read the same signed documents through the source port. |
| [0015](0015-configuration-kinds.md) Configuration kinds | [0023](0023-the-fields-of-the-configuration-kinds.md) | The open question on the field names and schemas is decided; the lock mode is the bucket's, retention is in days, and the catalogue carries the action names until the table's generator moves. |
| [0023](0023-the-fields-of-the-configuration-kinds.md) The fields of the configuration kinds | [0028](0028-the-catalogue-names-the-meters-of-each-action.md) | `AuditCatalogue` also carries `action_meters`, the meters of each action, before the table. |
| [0008](0008-the-log.md) The log | [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md) | "A crash leaves all of that or none" is kept by adopting both logs at a start, with the usage log written first and the usage events adopted without their record held. |
| [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) The writer moves here first and reads NATS JetStream | [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) | On Kubernetes, `audit-seal` is not in the writer's pod: it is a Deployment of its own per project, reached over TLS, and a caller's role comes from its projected ServiceAccount token, not its uid. |
| [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md) The writer writes the usage log first | [0030](0030-a-held-usage-event-whose-message-is-refused-is-voided.md) | The held events of a message refused when it comes again are voided in the usage log's seal entry, and no longer stay without a record for good. |
| [0027](0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md) The writer's publisher pins file | [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md) | The pins file is rendered from the installation's publisher list, with each co-signer's `co_signs` cut to the kinds audit reads. |
| [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) On Kubernetes, `audit-seal` is a pod of its own | [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md) | The seal hosts of an environment share one KMS wrapping key; the log key and the store of wraps stay the project's, and `--installation` names the project. |
| [0001](0001-purpose-scope-and-neighbours.md) Purpose, scope and neighbours | [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) | "Not a limit check" holds: audit admits nothing. A product's quota admission is truvity/quota's, and sluis has no limit check (sluis 0067, 2026-12-11). |
| [0006](0006-the-usage-class.md) The usage class | [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) | A call may carry the message id; a product whose effect cannot be undone records after it through an outbox with the fixed id; the limit check of products is not sluis's. |
| [0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md) The writer writes the usage log first | [0033](0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md) | With a consumption stream configured, a message with usage is acknowledged after its events are published. |
| [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) A product may supply the message id | [0035](0035-the-message-id-is-made-when-the-message-is-built.md) | The product makes the id when it builds the message: at the start of the operation for the required call, at the action the message records for an outbox, never at an earlier reservation or attempt. |
| [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) On Kubernetes, `audit-seal` is a pod of its own | [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) | C1 and C3: a list of issuers, and callers named by canonical workload name. |
| [0002](0002-pieces-and-holders.md) The pieces, the transport and who holds what | [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) | The transport's identity line also takes a verified workload token. |
| [0013](0013-access.md) Access | [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) | The token-source declaration takes a list of issuers. |
| [0002](0002-pieces-and-holders.md) The pieces, the transport and who holds what | [0040](0040-the-emitter-is-a-block.md) | The emitter's form for a process that is not in Go: a Go process beside the product serves it through the emitter block, instead of the product linking the library. |
| [0002](0002-pieces-and-holders.md) The pieces, the transport and who holds what | [0037](0037-one-shared-audit-installation-for-each-vendor-and-customer.md) | The indexer, the index and the reader run as one shared installation for each vendor and customer, apart from the products. The writer and its archive stay with each project. |
| [0012](0012-search-and-the-reader-api.md) Search and the reader API | [0037](0037-one-shared-audit-installation-for-each-vendor-and-customer.md) | The index is one PostgreSQL database for each vendor and customer, rebuilt by `audit reindex`, with no copy of the record and no full-text table over content. |

## What each record replaces

There is no history to archive here. This table says where each decision came from, so that a reader of the older records finds its successor. A record of sluis that moved here keeps its number in sluis, with a "moved to" note.

### From sluis

| sluis record | Subject | Now |
|---|---|---|
| 0028 Audit pieces | Four pieces, transport, search, access, the front | [0002](0002-pieces-and-holders.md) (pieces, transport), [0012](0012-search-and-the-reader-api.md) (search, index, reader), [0013](0013-access.md) (access, audit alone), [0014](0014-the-front-the-console-page-and-audit-verify.md) (front) |
| 0029 The audit log | Projects, tiled log, sealing, counted loss, fence, witnesses, locks, encryption, pseudonyms, retention, tiers, profiles | [0003](0003-the-neutral-model.md), [0005](0005-the-security-class.md) (counted loss), [0008](0008-the-log.md), [0009](0009-witnesses-and-verification.md), [0010](0010-lock-modes-retention-and-compliance-floors.md), [0011](0011-evidence-encryption-and-pseudonyms.md) |
| 0030 Audit records and the usage stream | OCSF record, `unmapped.sluis`, catalogue, class mapping, export, usage stream | [0004](0004-the-record-format.md), [0006](0006-the-usage-class.md), [0012](0012-search-and-the-reader-api.md) (export); the class mapping of sluis's actions stays in sluis as its action table |
| 0040 Meters | Meters, outcomes, immutability, the period | [0007](0007-meters.md) |
| 0046 Usage records | The usage class, and the limit check | The usage class is [0006](0006-the-usage-class.md). sluis has no limit check and no counters of use. sluis has no quota limits: its operations are held back by rate limits (Cloudflare's WAF at the edge, then entry's token buckets) and policy caps on mints, never by a count of use per customer or product ([sluis 0067](https://github.com/truvity/sluis/blob/main/docs/decisions/0067-sluis-has-no-quota-limits-its-operations-are-held-back-by-rate-limits-and-policy-caps-only-and-a-product-checks-its-own-quota.md)). |
| 0039 Quota allowance | The allowance engine | Superseded in sluis, not carried here. audit holds no balance. |

### From audit-v1 (archived)

audit-v1's records are history, in the [archived repository](https://github.com/truvity/audit-v1/tree/master/docs/decisions). What is still valid was carried over, and the rest was left.

| audit-v1 record | Carried over as | Left because |
|---|---|---|
| 0001 Record schema, Protobuf with JSON Schema slots | The no-float rule, the bounds and the bounded free text ([0004](0004-the-record-format.md)) | The record format is OCSF now |
| 0002 Profiles and framework presets | The clause-cited presets as floors ([0010](0010-lock-modes-retention-and-compliance-floors.md), [compliance profiles](../reference/compliance-profiles.md)) | A profile no longer makes a copy of the records |
| 0003 S3 Object Lock as the record | Lock modes ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | The tiled log is the record |
| 0004 Sink interface and transports | The transport ([0002](0002-pieces-and-holders.md)) | The sink is atoom's transport port |
| 0005 Identity tiers and pseudonymisation | Pseudonyms ([0011](0011-evidence-encryption-and-pseudonyms.md)) | Tiers and the key directory are not carried over |
| 0006 Search contract | The filter grammar, cursors, facets, get, export and the tail ([0012](0012-search-and-the-reader-api.md), [reader API](../reference/reader-api.md)) | |
| 0007 Authentication and authorization plug points | Access ([0013](0013-access.md)) | Plug points are Cedar and the token source now |
| 0008 Digest chain and verification | "What a chain proves depends on who holds the key" ([0009](0009-witnesses-and-verification.md)) | The digest chain is replaced by signed checkpoints |
| 0009 Versioning policy | | Replaced by the release rules of [0016](0016-distribution-and-the-lambda-shape.md) |
| 0010 Key providers | | The `seal` block and the key port |
| 0011 One installation per service or product | | One audit per scope ([0002](0002-pieces-and-holders.md)) |
| 0012 Two deliveries and a durable ack | The durable acknowledgement ([0002](0002-pieces-and-holders.md), [0008](0008-the-log.md)) | |
| 0013 No pseudonymisation keys by default | | A person is always a pseudonym here |
| 0014 Lock modes and store tiers | Lock modes and tiers ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | |
| 0015 Schema ids on GitHub Pages | | Schemas are published with each release ([0004](0004-the-record-format.md)) |
| 0016 Three parts installed independently | | The pieces ([0002](0002-pieces-and-holders.md)) |
| 0017 Sink durability and transports | The transport rules ([0002](0002-pieces-and-holders.md)) | |
| 0018 v1 bucket layout | | The log layout is `tlog-tiles` ([reference/log-layout.md](../reference/log-layout.md)) |
| 0019 Seals | | Replaced by checkpoints and witnesses ([0008](0008-the-log.md), [0009](0009-witnesses-and-verification.md)) |
| 0020 Observe follows the bucket | | The indexer follows checkpoints ([0012](0012-search-and-the-reader-api.md)) |
| 0021 One validated configuration file | | Configuration kinds ([0015](0015-configuration-kinds.md)) |
| 0022 Contracts, proto and Connect | | Ports are atoom's ConnectRPC contracts |
| 0023 Archive retention and lifecycle | Retention and tiers ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | |
| 0024 Indexer and query are separate processes | The split ([0002](0002-pieces-and-holders.md), [0012](0012-search-and-the-reader-api.md)) | |
| 0025 Configuration is immutable per instance | | Signed configuration that reloads ([0015](0015-configuration-kinds.md)) |

Not carried over at all: audit-v1's bucket layout, its digest chain and seals, one installation per application, key tiers, the Pulumi library and the chart.

## Archive

`archive/` holds records that a later record superseded. It is empty: the first set has not been superseded yet.
