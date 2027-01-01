# audit requirements

[`audit.yaml`](audit.yaml) is the source of truth for what audit must do. Each requirement is one clause with one [RFC 2119](https://www.rfc-editor.org/rfc/rfc2119) keyword and one testable behaviour. The records explain why. The rows say what to test.

The rows moved here from the area `AUDIT` of [sluis's requirements](https://github.com/truvity/sluis/blob/main/docs/requirements/audit.yaml). This page says what changed on the way.

## Fields of a row

| Field | Rule |
|---|---|
| `id` | `REQ-AUDIT-nnn`. Stable, and never reused. |
| `area` | `AUDIT` |
| `split_from` | The id of the longer row this clause was cut from. Clauses sit next to their parent, so ids are not always in order. |
| `statement` | One clause with one keyword: MUST, MUST NOT, SHOULD or MAY. The keyword equals `level`. |
| `rationale` | Why the rule exists |
| `level` | `MUST`, `SHOULD` or `MAY` |
| `status` | `done`, `partial` or `planned`, as the rule stood in sluis when it moved. The code is in sluis and atoom until it moves here. `withdrawn` is for a row that no longer applies. |
| `owner` | `audit`, or `sluis` for a row that stays in sluis |
| `runtimes` | Absent when the row applies in every shape of installation. Otherwise a list of `host`, `kubernetes` and `serverless`. |
| `verification` | How the rule is proved: `test-vectors`, `integration-test` or `manual`, with a short description. A MUST has at least one. |
| `stays_in_sluis`, `link` | For a row owned by sluis: why it stays, and the link to its row in sluis |

A row that no longer applies gets `status: withdrawn` and `superseded_by`. It is never deleted. Ids are not renumbered.

## What changed in the move

- **Ids are kept.** All 181 live rows keep their sluis id, so a link or a test name keeps working. This is the clearest re-keying: none.
- **The 11 withdrawn rows are dropped.** Their ids stay reserved and are never reused: REQ-AUDIT-006, 018, 065, 086, 097, 102, 104, 105, 133, 134 and 135. They were about a notary actor, a per-subject key, a board copy job, an OCSF extension and a separate usage key, and each was replaced by a live row.
- **`split_from` is kept** where the parent stayed, and every parent did.
- **The words follow the neutral model** ([0003](../decisions/0003-the-neutral-model.md)): scope for boundary, `unmapped.<product>` for `unmapped.sluis`, the `seal` block for the key service, the `state` block for the store actor, "the configuration check" for sluis's command, "the front" for its edge actor, and "component" for actor.
- **Rows that need an installation to prove them** keep their `verification` as a short, neutral line. The hardware checks of one installation are not carried here.
- **Dropped fields:** the sluis issue numbers, the milestones and the gap keys of sluis's roadmap, the standards register ids (which name sluis's own register), the feature tags, and the paths of sluis's tests and actors.

## Rows added in audit

REQ-AUDIT-193 to 195 are new in audit. They say which identifiers a usage event must carry and that the organisation is optional ([0017](../decisions/0017-the-organisation-of-a-usage-record-is-optional.md)).

REQ-AUDIT-196 to 203 are new in audit ([0019](../decisions/0019-floors-are-a-declared-switch.md), proposed). They replace REQ-AUDIT-058, 059, 060, 136, 137 and 172, which named a production scope and are withdrawn: the floors apply by a log's declared `floors`, `enforce` or `report`, `enforce` when absent, and no name is a switch.

REQ-AUDIT-204 to 207 are new in audit ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). They are the rules of `audit-seal`, audit's host of the `seal` block: a strict store of wraps, no call from a uid without a role, and what the writer and an emitter may do.

REQ-AUDIT-262 to 266 are new in audit ([0031](../decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). On Kubernetes, the writer and `audit-seal` run in separate pods; the seal host admits a network caller only by a projected ServiceAccount token over TLS, refuses a role for its own, a default or a wildcard ServiceAccount, and takes one writer identity.

REQ-AUDIT-297 is new in audit ([0049](../decisions/0049-the-names-in-a-usage-event-have-one-form.md)): the names in a usage event have one form in the emitters, the writer and the configuration loader.

REQ-AUDIT-279 to 285 are new in audit ([0038](../decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)). They are the rules of a seal host with a list of issuers, beside REQ-AUDIT-263, which stays the row of the one issuer: a closed list of algorithms for each issuer (279), a lifetime cap of at most one hour and a skew of at most five minutes (280), exactly one audience (281), the issuer and the exact subject as the identity, with the reason `caller` for an unlisted one (282), fail closed for each issuer on its own key set (283), the canonical refusals and the binding of a Kubernetes subject to its own namespace, ServiceAccount, trust domain and cluster, with the seal host's own account refused in any cluster (284), and a readiness that follows the issuers of the writer (285).

REQ-AUDIT-289 to 292 are new in audit ([0047](../decisions/0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md)): a caller of the seal host acts for its own project alone when it seals, signs and hashes, and has a limit of calls and of new data keys.

REQ-AUDIT-293 to 296 are new in audit ([0048](../decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)): the list of erased tenants is never shortened, the seal host refuses every key on it, the writer refuses late messages of an erased tenant and goes on, and, planned, an `Erase` touches listed keys alone.

REQ-AUDIT-267 to 269 are new in audit and planned ([0032](../decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). Where an environment's seal hosts share one wrapping key, each project names itself in `--installation` and keeps its own store of wraps. REQ-AUDIT-269, the co-signer, is withdrawn by REQ-AUDIT-278.

REQ-AUDIT-240 to 242 are new in audit ([0022](../decisions/0022-the-usage-envelope.md)). They fix the envelope of a message with usage events, the reader's refusals of a malformed one, and the bound of 64 events.

REQ-AUDIT-243 is new in audit ([0028](../decisions/0028-the-catalogue-names-the-meters-of-each-action.md)): the catalogue names the meters of each action, so that the writer can refuse a meter its action does not declare.

REQ-AUDIT-244 to 249 are new in audit, with the writer's usage path ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md), [0007](../decisions/0007-meters.md)): the usage log written first and both logs adopted at a start, the held usage events, the writer's refusals of a retired meter, another unit, an outcome the meter does not record, another source or time, the usage log sealed only for a batch with usage, and the Meter document that the writer reads.

REQ-AUDIT-257 to 260 are new in audit ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)): the void of the held usage events of a refused message, its subtraction by every reader, a start that clears the held events of a record it adopts, and the lease checked between the two logs.

REQ-AUDIT-208 to 219 are new in audit ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7), [0023](../decisions/0023-the-fields-of-the-configuration-kinds.md)). They are the rules of the configuration loader: one source, the sequence (the signature of REQ-AUDIT-209 is withdrawn by REQ-AUDIT-278), the last good set, no start without a valid set, and the checks of each kind.

REQ-AUDIT-270 and 271 are new in audit (record 0032): `audit-config sign` writes only a document that verifies under its keys and whose payload fits its kind, and `audit-config verify` refuses what the writer would refuse. Both are withdrawn by REQ-AUDIT-278.

REQ-AUDIT-220 to 223 are new in audit, with the move of the writer ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md), [0025](../decisions/0025-a-record-with-no-tenant.md)): the writer seals without a grant, starts only on the documents of its own scope and project, seals a record under the key of the tenant it names, and seals a record that names none under the scope's own key with no tenant in its entry. REQ-AUDIT-250 is the TLS server name of the writer's NATS connection, taken only over TLS. REQ-AUDIT-227 to 230 come from the security review of `audit-writer`: NATS credentials only over TLS, the consumer of record 0020, the bucket of the AuditLog against the blob switch, and the owner of the pins file. REQ-AUDIT-225 and 226 are the writer's publisher pins file ([0027](../decisions/0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md)). REQ-AUDIT-224 is the writer's floor of a JetStream consumer's ack wait ([0026](../decisions/0026-the-writers-batch-bound-and-the-ack-wait.md)). REQ-AUDIT-222 and 223 replace REQ-AUDIT-020 and 152, which routed every record to a tenant, the operator's when it named none, and are withdrawn. REQ-AUDIT-159, 181 and 182, the writer's grants of sluis's policy, stay sluis's: audit's writer asks no policy service.

REQ-AUDIT-231 to 236 are new in audit, with the writer's lease ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#one-active-replica-by-lease)): the lease item and its strict store, the figures of the lease, the holder that stops before its lease expires, the standby that neither reads nor writes, the fence of the epoch, and the epoch in the state, the checkpoints and the seal entries.

REQ-AUDIT-237 to 239 are new in audit ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#what-moves), [releasing](../release.md#packages-and-images)): a release publishes every program in every form from the bytes its candidate smoked, an image is distroless and runs as a user that is not root, and every pushed image carries a provenance attestation.

REQ-AUDIT-251 to 256 are new in audit, with the failover of the lease ([writer state](../reference/writer-state.md#the-lease-and-its-epoch)): the holder's stop point as the deadline of its writes, the epoch written at the takeover, a lost reply that keeps the lease, a stale partial bundle skipped, a stale full bundle that stops the log and says so, and the takeover on the standby's own clock. REQ-AUDIT-256 replaces REQ-AUDIT-234, which counted the expiry of the holder's clock, and is withdrawn.

REQ-AUDIT-330 to 338 are new in audit ([0046](../decisions/0046-an-event-may-say-when-it-occurred.md)): an event may carry the time of its action, what the emitter refuses of it, and that the writer takes a record built later. REQ-AUDIT-339 is new in audit: the products of an AuditLog are exactly the project's own name (records [0002](../decisions/0002-pieces-and-holders.md) and [0047](../decisions/0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md)). REQ-AUDIT-272 is new in audit ([0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)): the message id a caller may supply. REQ-AUDIT-273 to 276 are new in audit ([0033](../decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)): the consumption stream. REQ-AUDIT-277 is new in audit ([0040](../decisions/0040-the-emitter-is-a-block.md)): the emitter is the library inside each application, or the same library behind the emitter block in a sidecar of the application's pod. It replaces REQ-AUDIT-012, which is withdrawn.

REQ-AUDIT-278 is new in audit ([0041](../decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)): the loader reads a plain document from its source, refuses a missing or malformed one, and asks for no signature. It replaces REQ-AUDIT-209, 225, 226, 230, 269, 270 and 271, which are withdrawn: the signature check, the publisher pins file and its mode and owner, the co-signer, and `audit-config sign` and `verify`. The code that they described is removed.

REQ-AUDIT-298 is new in audit ([0043](../decisions/0043-the-writer-does-not-compare-releases.md)): the writer refuses a record for its release only when it is not a semantic version. It replaces REQ-AUDIT-146, which refused a release newer than the catalogue's, and is withdrawn.

REQ-AUDIT-343 is new in audit: the path of a refusal for a schema that an emitter library gives, to a table's caller and to a caller of the Go `Schemas.Validate` alike, holds only names that the schema declares, as the writer's does (REQ-AUDIT-340).

REQ-AUDIT-344 is new in audit: the seal host takes a `Seal` and a `Mac` only under a tenant id or the scope's own key.

REQ-AUDIT-345 to 353 are new in audit and planned ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md)): which actions never go through an outbox, the age limit of `SendMessage`, what a relay does with a row it cannot send, the repair with `original_id`, and rows of an erased tenant.

REQ-AUDIT-354 is new in audit ([0040](../decisions/0040-the-emitter-is-a-block.md)): the emitter block refuses a request with a field that it does not know.

REQ-AUDIT-320 to 329, 341 and 342 are new in audit ([0045](../decisions/0045-every-data-key-has-a-recovery-key.md)): the recovery keys of the seal host, their refusals at the start, the start without one only when a flag says so, its warning, and the command that prints the wrapping public key. The metric, a recovery key before the first production record and the tried restore are planned.

REQ-AUDIT-355 to 376 and 398 are new in audit, planned except 357, 361, 362 and 369 (partial), 365 and 372 ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)): every program reports through `EmitterService`, what `audit-receiver` refuses and keeps secret, and what a product that calls it does. REQ-AUDIT-355 replaces REQ-AUDIT-277, which is withdrawn. REQ-AUDIT-413 ([0055](../decisions/0055-a-short-cut-of-the-queue-is-up-to-half-the-callers-limit.md)) replaces REQ-AUDIT-398, which is withdrawn; 413 is partial.

REQ-AUDIT-399 is new in audit: no schema needs to name `lost` ([0005](../decisions/0005-the-security-class.md)).

REQ-AUDIT-377 to 388 and 390 to 397 are new in audit ([0051](../decisions/0051-an-operator-opens-one-entry-or-wraps-the-keys-again-with-a-command-of-its-own.md)): `audit-seal open` and `audit-seal rewrap`, their two roles, their records, their alert and the daily comparison. The commands' rows (378 to 387, 391, 392, 394, 395 and 397) are done; those of the installation (377, 388, 390, 393 and 396) are planned.

REQ-AUDIT-389 is new in audit and planned ([0053](../decisions/0053-a-signature-that-leaves-the-product-waits-for-its-record.md)): a signature that leaves the product waits for its record.

REQ-AUDIT-400 to 407 are new in audit, planned only 405, and 407 is partial ([0054](../decisions/0054-a-caller-may-replace-a-persons-identifier-itself.md)): a caller may send a ready pseudonym in place of a person's identifier, what the server refuses of it, the public way to make one, and the scope that the receiver shows.

REQ-AUDIT-408 to 411 are new in audit: what `audit-writer verify` refuses, what it needs and prints, and that a copy taken while the writer writes verifies ([`audit verify`](../reference/audit-verify.md)).

## Rows that stay in sluis

14 rows are marked `owner: sluis`, with a link to sluis's copy. They are the rows audit does not own:

| Rows | Why they stay |
|---|---|
| REQ-AUDIT-078, 079, 081 | The embedding of the audit page in sluis's console, its browser session, its writes and the exchanged token that reaches the front. The page is audit's ([0014](../decisions/0014-the-front-the-console-page-and-audit-verify.md)). The embedding is sluis's. |
| REQ-AUDIT-122, 123, 165 | Actions of sluis: a step-up, an issued certificate, a change across tenants |
| REQ-AUDIT-159, 160, 181, 182, 184, 185 | The sealed grant of sluis's policy actor that its key service checks. audit's own second check is open ([0013](../decisions/0013-access.md)). |
| REQ-AUDIT-019, 180 | The roll-forward after a restore, and the idle write rate of an installation |

**The limit check also stays out of audit.** A product's quota admission is truvity/quota's ([0034](../decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)). sluis has no quota limits: its operations are held back by rate limits (Cloudflare's WAF at the edge, then entry's token buckets) and policy caps on mints, never by a count of use per customer or product ([sluis 0067](https://github.com/truvity/sluis/blob/main/docs/decisions/0067-sluis-has-no-quota-limits-its-operations-are-held-back-by-rate-limits-and-policy-caps-only-and-a-product-checks-its-own-quota.md)). A limit check counts its own admissions. It never reads the usage log or the stream.

## Open

- **Open: the rows of the second check on Open.** When record [0013](../decisions/0013-access.md) decides how audit alone makes the second check, rows are added here, and the sluis-owned grant rows are mirrored or withdrawn as it says.
- **Open: a row for each decision's planned part.** The decisions name planned work for the Lambda shape ([0016](../decisions/0016-distribution-and-the-lambda-shape.md)), the neutral product object and the registry of tenants. Rows are written with the work.

## The check

CI parses the file. A fuller check of the schema, the one keyword in each statement, unique ids and the verification of each MUST moves with the check scripts from sluis. **Open:** until then, `.github/scripts/check.py` checks that the YAML parses, that ids are unique and that the keyword of each statement matches its level.
