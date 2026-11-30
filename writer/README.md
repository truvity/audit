# writer

The audit writer ([0002](../docs/decisions/0002-pieces-and-holders.md), [0008](../docs/decisions/0008-the-log.md)): it takes the messages of its project from the transport, checks them against the project's catalogue, drops the ones it has already sealed, seals each record under its tenant's evidence key, appends the entries to a C2SP tiled log in the project's bucket, and has the `seal` port sign a checkpoint for every batch. It acknowledges a message only once the checkpoint that covers it is durable.

The Go module is `github.com/truvity/audit/writer`, and the package `internal/writerd`. It moved from sluis's `actors/writer` ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md)). The log, the [writer state](../docs/reference/writer-state.md), the segments, the quarantine and the clock rules did not change (the usage path came later, [0029](../docs/decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)), so a log that sluis's writer began goes on here with the same objects, but for one thing: a record that names no tenant has no tenant in its entry and is sealed under the scope's own key ([0025](../docs/decisions/0025-a-record-with-no-tenant.md)), where sluis's writer gave it its default tenant. The checks over the catalogue use the [emitter module](../emitter/README.md) (`Canonical`, `ParseSchemas`, `ValidRelease`). Only the side that faced sluis changed.

## The host's side

The writer serves nothing and knows no socket. Its host fills four ports (`internal/writerd/ports.go`):

| Port | What the writer calls | What fits it |
|---|---|---|
| `Documents` | `AuditLog`, `AuditCatalogue` (with its `action_meters`, [0028](../docs/decisions/0028-the-catalogue-names-the-meters-of-each-action.md)) and the `Meter` items of its project, as plain Go values, already verified by the host. The writer refuses an `AuditLog` that names another scope or project than its own. | `audit-writer`'s adapter over audit's configuration loader (`cmd/audit-writer/documents.go`) |
| `Keys` | atoom's `seal` port: `PublicKey` and `Sign` under the purpose `log`, and `Seal` under `evidence`. It has no `Open`, and the writer presents no grant: the rules of its seal host admit it. A record that names no tenant is sealed under the scope's own key, the seal scope `""`, at `[scope, "-", kind, id]` ([0025](../docs/decisions/0025-a-record-with-no-tenant.md)). | The generated client of the seal port, or the in-process `*seal.Block` (atoom 0.12.0) |
| `Blob` | atoom's blob port: `Create` is the write-once fence, and `Put` replaces only the two pointers that the host declares to its driver (`writerd.Pointers`: `checkpoint` and `writer-state`). | The generated client of a driver's socket, or the in-process `*s3.Service` of `blob/s3` (atoom 0.12.0) |
| `Transport` | atoom's transport port: one receive stream at a time, and the acknowledgement. The message is `Message { id, payload }`. A payload that begins with `{` is a bare record. One that begins with `0x01` is the envelope of [0022](../docs/decisions/0022-the-usage-envelope.md), split with the emitter's `SplitPayload`: its record goes to the audit log and its usage events to the usage log ([usage event](../docs/reference/usage-event.md)), and a malformed one is refused whole with the reason `usage`, its record giving the tenant of the quarantined copy. Any other payload is refused as `canonical`. | `TransportClient` over the generated client, on a socket or atoom's in-process transport |

## State

| Part | State |
|---|---|
| The package and its tests | Built. Every test that moved from sluis passes here, except those of sluis's policy grant, which is gone ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). |
| The go-writer fixture | Built: `internal/writerd/testdata/go-writer`, a log this writer made, for the interoperability test of sluis's Rust indexer. `TestExportFixture` makes it again. |
| The binary `audit-writer` (`serve`, `check`, `version`) and its flags | Built: `cmd/audit-writer`. Each switch of [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#how-it-runs) is exactly one: `--transport-nats` (with `--nats-stream`, `--nats-consumer`, `--nats-creds` or `--nats-token-file`, `--nats-ca`) or `--transport-socket`; `--blob-s3` or `--blob-socket`; `--config-dir` or `--source-appconfig APP/ENV`. Then `--seal-socket` and `--publisher-pins`. `transport/nats`, `blob/s3`, `source/file` and `source/appconfig` are linked in the process. The JetStream consumer must be the one [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#how-it-runs) asks for: durable, pulled, with an explicit acknowledgement and an ack wait over 30 seconds ([0026](../docs/decisions/0026-the-writers-batch-bound-and-the-ack-wait.md)). A credentials file or a token goes only over TLS (`tls://` servers, or `--nats-ca`). The signed `AuditLog`'s bucket must be the one of `--blob-s3` (driver `s3`, the same name); a driver beside the process (`--blob-socket`) does not say which it is, so that comparison is planned. The documents come from audit's configuration loader ([config/](../config/README.md)): `AuditLog`, `AuditCatalogue` and `Meter`, read through the source of the flags, verified under the publisher pins, refused for another project or scope, and checked with the writer's own `CheckCatalogue` before a set is applied. The pins file holds sluis's `publishers` block exactly, as plain JSON ([0027](../docs/decisions/0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md)). Each entry has a `kid`, a `public_key` (one PEM `PUBLIC KEY` block of an EC P-384 key), an `spki_sha384` pin that must match the key, and, for a co-signer, `co_signs`. A file that group or others can write, or whose owner is neither root nor the writer's own uid, is refused. |
| The usage path | Built: the checks of a usage part, the usage log under `usage/<log>/` with its own origin and the same log key, the usage log written before the audit log and both registered in one put of the state, and the usage events a crash left without their record held in `usage_held` ([0029](../docs/decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)). `audit-writer` reads the `Meter` document too, and does not start without one; a project with no meter publishes one with no item. The redelivery tests run atoom's `transport/nats` on an embedded NATS server and `transport/sqs` on a queue in memory. |
| The image | Planned |
| The lease and its epoch | Planned |
| `audit-seal`, the host of the `seal` block | Planned |

## Run the tests

```sh
devbox run -- just go-test
```

The tests read the shared vectors of `../emitter/vectors/`. They verify every log they write with a verifier of their own that shares no code with the writer, until `audit verify` moves here ([plan](../docs/plan.md) step 4).
