# audit

A tamper-evident record of what a system did and what it used. Products emit records, a writer seals them into a signed, witnessed log, and auditors read and verify the log with standard tools.

audit keeps two kinds of record, and they fail differently:

- **Security audit records** say what happened: a sign-in, a grant, a change, a refusal. They are OCSF events. A record may be lost when the transport is full, but the loss is counted, and audit never blocks an operation that does not need its record.
- **Usage records** say what was used: a meter, a unit and an amount for a customer and a product, and for an organisation when the emitting product knows it. They are CloudEvents. A usage record is never dropped. The operation that produces it fails when the record is not accepted.

Both go into logs of the same shape: a [C2SP `tlog-tiles`](https://c2sp.org/tlog-tiles) log in a blob store, written once, signed per batch, cosigned by witnesses, and sealed per tenant so that a tenant's exit destroys what is personal and keeps what is evidence.

## What audit is not

- **Not a SIEM.** It exports OCSF to one.
- **Not a log pipeline.** Telemetry stays in OpenTelemetry. A record points at a trace and never carries one.
- **Not billing.** It holds no price, plan, balance or invoice. A product builds its bills from the usage log.
- **Not an identity product and not a key store.** Sign-in is [sluis](https://github.com/truvity/sluis) or any other issuer. Keys are atoom's `seal` block.

## The pieces

| Piece | Language | What it does |
|---|---|---|
| Emitter | Go and Rust | A library in each emitting process. Builds one message from one call. |
| Transport | atoom port | Carries messages from emitters to the writer. |
| Writer | Go | Validates, removes duplicates, seals batches into the logs. |
| Witness | Go | Cosigns the writer's checkpoints. Optional. |
| Indexer and reader | Rust | The indexer builds the search index from the log. The reader serves the audit API. |

audit is built on [atoom](https://github.com/truvity/atoom) ports (blob, transport, index, key, source, store) and its `seal` and `state` blocks. [Record 0002](docs/decisions/0002-pieces-and-holders.md) says who holds what.

## Status

The emitters are built and released, security and usage, in Go and Rust ([emitter/](emitter/README.md)), and so are the configuration kinds and their loader ([config/](config/README.md)), `audit-seal` ([seal/](seal/README.md)) and `audit-writer` ([writer/](writer/README.md)): the latest release is 0.25.0 ([CHANGELOG.md](CHANGELOG.md)). The writer stores usage events in the usage log and can republish each accepted one on a consumption stream ([0033](docs/decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md), off by default), and a product may supply the message id, so that a retry stores one fact ([0034](docs/decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md), [0035](docs/decisions/0035-the-message-id-is-made-when-the-message-is-built.md)). What does not run here yet: the writer that runs in production is still [sluis](https://github.com/truvity/sluis)'s until its switch, the first indexer and reader and `audit verify` are inside sluis, and the blob, transport and index ports and their first drivers are atoom's. [The plan](docs/plan.md) gives the steps in order: the writer's deployment, then the moves of the indexer and reader and of `audit verify`, then the witness. Each page and record says what is built and what is planned. The requirement rows in [docs/requirements/audit.yaml](docs/requirements/audit.yaml) carry a status for each rule: `done`, `partial` or `planned`.

## Read next

- [The plan](docs/plan.md): what is built and the steps that come next, with what each needs from atoom and sluis.
- [Decision records](docs/decisions/README.md): the design, one subject per record, 0001 to 0035.
- [Reference](docs/reference/README.md): record fields, the log layout, the reader API, the usage event, `audit verify`, configuration kinds, compliance profiles, threats and the glossary.
- [Runbooks](docs/runbooks/README.md): verify a log, investigate a failed verification, place a legal hold, rebuild the index, handle quarantine, recover from a writer or witness outage.
- Usage and quota: [0033](docs/decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md) (the consumption stream), [0034](docs/decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) (the message id; quota admission is not audit's), [0035](docs/decisions/0035-the-message-id-is-made-when-the-message-is-built.md) (when the id is made) and the [usage event](docs/reference/usage-event.md).
- [Requirements](docs/requirements/README.md): the testable rules.
- [Releasing](docs/release.md): the versions, the tags and the release workflow. [CHANGELOG.md](CHANGELOG.md) says what each release holds.

## Neighbours

| Repository | Relation |
|---|---|
| [atoom](https://github.com/truvity/atoom) | Ports, drivers, blocks and conformance kits that audit is built on. |
| [sluis](https://github.com/truvity/sluis) | The identity product. It emits records, maps its boundary to an audit scope, and embeds the audit console page. It runs no limit check. sluis has no quota limits: its operations are held back by rate limits (Cloudflare's WAF at the edge, then entry's token buckets) and policy caps on mints, never by a count of use per customer or product ([sluis 0067](https://github.com/truvity/sluis/blob/main/docs/decisions/0067-sluis-has-no-quota-limits-its-operations-are-held-back-by-rate-limits-and-policy-caps-only-and-a-product-checks-its-own-quota.md)). |
| [quota](https://github.com/truvity/quota) | Admission against per-customer limits. A library over atoom's store port that a product runs. It never reads usage. |
| [session](https://github.com/truvity/session) | Browser sessions. It emits security records and never usage records. |
| [audit-v1](https://github.com/truvity/audit-v1) | The archived first audit. History only. |

## Licence

MIT. See [LICENSE](LICENSE).
