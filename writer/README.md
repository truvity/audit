# writer

The audit writer ([0002](../docs/decisions/0002-pieces-and-holders.md), [0008](../docs/decisions/0008-the-log.md)): it takes the messages of its project from the transport, checks them against the project's catalogue, drops the ones it has already sealed, seals each record under its tenant's evidence key, appends the entries to a C2SP tiled log in the project's bucket, and has the `seal` port sign a checkpoint for every batch. It acknowledges a message only once the checkpoint that covers it is durable.

The Go module is `github.com/truvity/audit/writer`, and the package `internal/writerd`. It moved from sluis's `actors/writer` ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md)). The log, the [writer state](../docs/reference/writer-state.md), the segments, the quarantine and the clock rules did not change (the usage path came later, [0029](../docs/decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)), so a log that sluis's writer began goes on here with the same objects, but for one thing: a record that names no tenant has no tenant in its entry and is sealed under the scope's own key ([0025](../docs/decisions/0025-a-record-with-no-tenant.md)), where sluis's writer gave it its default tenant. The checks over the catalogue use the [emitter module](../emitter/README.md) (`Canonical`, `ParseSchemas`, `ValidRelease`). Only the side that faced sluis changed.

## The host's side

The writer serves nothing and knows no socket. Its host fills four ports, and a fifth under a lease (`internal/writerd/ports.go`):

| Port | What the writer calls | What fits it |
|---|---|---|
| `Documents` | `AuditLog`, `AuditCatalogue` (with its `action_meters`, [0028](../docs/decisions/0028-the-catalogue-names-the-meters-of-each-action.md)) and the `Meter` items of its project, as plain Go values, already checked by the host. The writer refuses an `AuditLog` that names another scope or project than its own. | `audit-writer`'s adapter over audit's configuration loader (`cmd/audit-writer/documents.go`) |
| `Keys` | atoom's `seal` port: `PublicKey` and `Sign` under the purpose `log`, and `Seal` under `evidence`. It has no `Open`, and the writer presents no grant: the rules of its seal host admit it. A record that names no tenant is sealed under the scope's own key, the seal scope `""`, at `[scope, "-", kind, id]` ([0025](../docs/decisions/0025-a-record-with-no-tenant.md)). | The generated client of the seal port, or the in-process `*seal.Block` (atoom 0.13.0) |
| `Blob` | atoom's blob port: `Create` is the write-once fence, and `Put` replaces only the two pointers that the host declares to its driver (`writerd.Pointers`: `checkpoint` and `writer-state`). | The generated client of a driver's socket, or the in-process `*s3.Service` of `blob/s3` (atoom 0.13.0) |
| `Store` | Only for a writer under a lease ([writer state](../docs/reference/writer-state.md#the-lease-and-its-epoch)): atoom's store port, `Capabilities`, `Get` and `Transact`, for the one lease item of the project. The store must declare strict durability. | The generated client of the store port, over a socket or atoom's in-process transport to `store/dynamodb` or `store/postgres` linked in the process |
| `Transport` | atoom's transport port: one receive stream at a time, and the acknowledgement. The message is `Message { id, payload }`. A payload that begins with `{` is a bare record. One that begins with `0x01` is the envelope of [0022](../docs/decisions/0022-the-usage-envelope.md), split with the emitter's `SplitPayload`: its record goes to the audit log and its usage events to the usage log ([usage event](../docs/reference/usage-event.md)), and a malformed one is refused whole with the reason `usage`, its record giving the tenant of the quarantined copy. Any other payload is refused as `canonical`. | `TransportClient` over the generated client, on a socket or atoom's in-process transport |

## State

| Part | State |
|---|---|
| The package and its tests | Built. Every test that moved from sluis passes here, except those of sluis's policy grant, which is gone ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). |
| The go-writer fixture | Built: `internal/writerd/testdata/go-writer`, a log this writer made, for the interoperability test of sluis's Rust indexer. `TestExportFixture` makes it again. |
| The binary `audit-writer` (`serve`, `check`, [`try`](#audit-writer-try), [`verify`](#audit-writer-verify), `version`) and its flags | Built: `cmd/audit-writer`. Each switch of [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#how-it-runs) is exactly one: `--transport-nats` (with `--nats-stream`, `--nats-consumer`, `--nats-creds` or `--nats-token-file`, `--nats-ca`) or `--transport-socket`; `--blob-s3` or `--blob-socket`; `--config-dir` or `--source-appconfig APP/ENV`; the seal host, `--seal-socket PATH` beside the process or `--seal-url https://HOST:PORT` on the network ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). There is no flag of publisher pins: the documents are plain ([0041](../docs/decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)). `transport/nats`, `blob/s3`, the file source of the config module and `source/appconfig` are linked in the process; `transport/nats` is receive-only, so it names no subject and no emitter. With `--seal-url` the writer dials with atoom's `DialTLS`: TLS 1.3 only, the seal host's certificate checked against `--seal-ca` (read again every 30 seconds) and the host of the URL, or `--seal-tls-server-name` when the certificate names another, and the projected ServiceAccount token of `--seal-token-file` (audience `audit-seal.<installation>`) read at every call. The URL is `https`, a host and a port, and nothing after. The JetStream consumer must be the one [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#how-it-runs) asks for: durable, pulled, with an explicit acknowledgement and an ack wait over 30 seconds ([0026](../docs/decisions/0026-the-writers-batch-bound-and-the-ack-wait.md)). A credentials file or a token goes only over TLS (`tls://` servers, or `--nats-ca`). `--nats-tls-server-name NAME` is the name the server's certificate must hold when it is not the host of the URL, such as a broker reached by a cluster's service name; it is taken only over TLS. The NATS connection is tried again for ever, after a refused login too; should it be closed for ever all the same, the writer ends with an error, for what runs it to start it again. The `AuditLog`'s bucket must be the one of `--blob-s3` (driver `s3`, the same name); a driver beside the process (`--blob-socket`) does not say which it is, so that comparison is planned. The documents come from audit's configuration loader ([config/](../config/README.md)): `AuditLog`, `AuditCatalogue` and `Meter`, read through the source of the flags as plain documents (`{kind, seq, payload}`, no signature; with `--config-dir`, from `<kind in kebab case>.json`), refused for another project or scope, and checked with the writer's own `CheckCatalogue` before a set is applied. Who may write a kind's document is the source's rule, which the installation holds. |
| The usage path | Built: the checks of a usage part, the usage log under `usage/<log>/` with its own origin and the same log key, the usage log written before the audit log and both registered in one put of the state, and the usage events a crash left without their record held in `usage_held` ([0029](../docs/decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)); the held events of a message refused when it comes again voided in the usage log's seal entry, and the lease checked between the two logs ([0030](../docs/decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)). `audit-writer` reads the `Meter` document too: it is required when the `AuditLog` declares a usage log, and optional otherwise. The redelivery tests run atoom's `transport/nats` on an embedded NATS server and `transport/sqs` on a queue in memory. **The consumption stream** ([0033](../docs/decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)), off by default: `--usage-nats-stream NAME` with `--usage-nats-subject SUBJECT` (with `--transport-nats`, on its connection; the stream is the deployment's and must exist), or `--usage-socket PATH` (the emit socket of a transport driver beside the process, such as the spool). The writer then publishes each usage event of a message it stored, in clear and under its event id, after the state and the checkpoints and before the acknowledgement, and a stream that does not take an event stops the acknowledgement. The `AuditLog` must declare a usage log. The state lists the stored messages whose events are not yet known to be published (`usage_to_publish`), so that a crash loses nothing. |
| A verified workload caller as the actor | Built: `--workload-emitters` lists the emitters allowed to write a record whose actor is a verified workload caller, type 4 with a canonical workload name ([0038](../docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md), 0039 ([#79](https://github.com/truvity/audit/pull/79)): the gate of the scope). Each entry is `<component>@<scope>` with the writer's scope. The default is empty, which refuses every such record with the reason `emitter`. A listed emitter's type 4 actor is held to the canonical form and is not compared with the emitter; type 3 still must equal the emitter. A listed emitter may also write a gate's refusal, whose actor is `unknown` with type 0 ([0039](../docs/decisions/0039-the-receiving-gate-records-the-verified-caller.md): a refusal names no verified caller), and only on class 6003 API Activity with the status Failure; any other `unknown` is refused with the reason `emitter`, as before. |
| The image | Built: `ghcr.io/truvity/audit/images/audit-writer`, with tarballs and packages ([packages and images](../docs/release.md#packages-and-images)) |
| The lease and its epoch | Built (`Config.Lease`, `internal/writerd/lease.go`): one active replica by a lease in the store port, the epoch in the state, the checkpoints and the seal entries ([writer state](../docs/reference/writer-state.md#the-lease-and-its-epoch)). `audit-writer` runs under a lease with `--lease-store dynamodb --lease-dynamodb-table NAME` (`store/dynamodb` linked in the process), `--lease-store postgres --lease-postgres-dsn-file FILE` (`store/postgres` linked in the process, below) or `--lease-store socket --lease-store-socket PATH`, and `--lease-duration`, `--lease-renew` and `--lease-skew` (30s, 10s and 5s by default). Without `--lease-store` it writes alone, as one writer per node on a board does. |
| The PostgreSQL lease store | Built: `--lease-store postgres` links atoom's [`store/postgres`](https://github.com/truvity/atoom/tree/master/store/postgres), for a lease in a product's own database ([0037](../docs/decisions/0037-one-shared-audit-installation-for-each-vendor-and-customer.md#the-writers-lease-store)). The libpq connection string is read once at the start from the file of `--lease-postgres-dsn-file`, never from the command line; `--lease-postgres-password-file` names a file of the password, read again at each new connection; TLS is the connection string's (`sslmode`, `sslrootcert`, `sslcert`, `sslkey`), and it must be `sslmode=verify-full` on every host the string names: a string that does not verify the server's certificate and name (no `sslmode`, whose default falls back to plain text, `require`, `verify-ca`, `allow`, `disable`) is refused at the start as a usage error. The writer removes every `PG*` environment variable before it connects, and logs their names: only the flags and their files configure the lease ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md)). The store's tables are in the schema of `--lease-postgres-schema` (`atoom_store` by default), and the deployment makes them with atoom's `postgres create-schema`, or the SQL of `postgres schema`: the writer makes no table. Before it believes the driver's strict durability, at the start and at `check`, the writer asks the server: fsync on, a primary and not a standby, the tables there and of the driver's version; otherwise it does not start. Durability across a failover of the server needs a synchronous standby, which is the deployment's. The contract tests run against a real PostgreSQL when `ATOOM_POSTGRES_DSN` holds a connection string, and skip without it (`internal/writerd/lease_postgres_test.go`). |
| `audit-seal`, the host of the `seal` block | Built, on a socket and on the network ([seal/](../seal/README.md)) |
| The binary `audit-config` ([below](#audit-config)) | Built: `cmd/audit-config`, with the writer's view of the documents in `internal/published`, which `audit-writer` uses too. |
| The chart on Kubernetes | Planned ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md#what-the-installations-chart-holds-per-project)) |

## audit-writer try

`audit-writer try` judges messages by the checks of the writer and **stores nothing**, so that a product, in any language, tests in its own CI that its messages would pass. It is the same binary and image as the writer, and it runs the same code: one function judges a delivery in the running writer and here.

```text
audit-writer try --project NAME --scope NAME --config-dir DIR
                 [--workload-emitters LIST] [--input FILE|-] [--output text|json]
```

| Flag | What it is |
|---|---|
| `--project`, `--scope` | Those of the writer whose rules judge; the `AuditLog` must name them |
| `--config-dir` | The directory of the plain documents: `audit-log.json`, `audit-catalogue.json` and, with a usage log, `meter.json`; optionally `audit-erasure.json`, the installation's [list of erased tenants](../docs/decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md) |
| `--workload-emitters` | The writer's flag of that name; empty by default |
| `--input` | The file of the deliveries; `-`, the default, is standard input |
| `--output` | `text`, the default, or `json`, one object per line |

There is no flag for a bucket, a key service, a lease store or a queue, no environment setting of try, and the command builds none.

### The input

One delivery per line: the transport contract's `atoom.transport.v1alpha1.Delivery` in the JSON mapping of protobuf. Blank lines are skipped.

```json
{"deliveryId":"1","emitter":"key@dev","message":{"id":"0192f3a0-0000-7000-8000-000000000000","payload":"<base64>"}}
```

| Member | What it is |
|---|---|
| `emitter` | The sender name **that the transport delivered**: `<component>@<scope>` when the driver is set right |
| `message.id` | The message id |
| `message.payload` | The payload in base64: the bare record, or the envelope of a record and its usage events |
| `deliveryId` | Taken and not used |

**Get the line from the real driver.** In the test, let the product emit through the driver that it deploys, with that driver's settings, receive the message on the consumer side of the transport port (`Receive`, which answers with `deliveries`), and write each delivery as one line, with the protobuf JSON encoder of the language (`protojson.Marshal` in Go). A sender name typed into a test by hand proves nothing about the driver: it passes while the deployed driver names the sender otherwise and the writer refuses every record.

### The answers

Each line gets one answer, and a summary ends the run. A refusal names the reason and the path of the writer's quarantine report, and no output holds a value of a record.

```text
line 1: would be accepted (checked, nothing was stored)
line 2: would be refused: reason emitter, path actor.user.uid (checked, nothing was stored)
summary: 1 would be accepted, 1 would be refused, 0 unreadable (checked, nothing was stored)
not checked: repeats, the sealing, the queue, the settings of the deployed driver, erased tenants
result: failed: refusals: 1 (checked, nothing was stored)
```

The same in `--output json`:

```json
{"line":1,"answer":"would be accepted","note":"checked, nothing was stored","stored":false}
{"line":2,"answer":"would be refused","reason":"emitter","path":"actor.user.uid","note":"checked, nothing was stored","stored":false}
{"summary":true,"result":"failed","failures":["refusals: 1"],"would_be_accepted":1,"would_be_refused":1,"unreadable":0,"not_checked":["repeats","the sealing","the queue","the settings of the deployed driver","erased tenants"],"note":"checked, nothing was stored","stored":false}
```

| Exit status | Meaning |
|---|---|
| 0 | At least one delivery was read, and all would be accepted |
| 1 | A refusal, a line that cannot be read, an input that cannot be read or an empty input; the summary says which |
| 2 | A usage error |
| 3 | The documents do not load, or a writer would not start on these settings |

- **Bounds.** A line over 4 MiB is not judged and fails the run. The validation of a record is bounded as in the writer: 5 seconds an attempt, refused at the third.
- **Time.** The time rules use the clock of the machine, and believe it: a record older than 14 days or more than an hour ahead is refused. So a recorded line stops passing; record it in the test run.
- **Erased tenants.** With `audit-erasure.json` in the directory, a record of a tenant whose `evidence` keys it lists is refused with the reason `erased`, as the writer refuses it. Without the file, the summary names erased tenants as not checked, as in the output above.
- **Not checked:** repeats, the sealing, the queue, and the settings of the deployed driver.

### An example

This makes the documents and one delivery by hand, to show the command. It proves nothing about a driver: see [the input](#the-input).

<!-- try-example -->
```sh
mkdir config
cat > config/audit-log.json <<'EOF'
{"kind":"AuditLog","seq":1,"payload":{"default":{"project":"example","scope":"dev",
 "bucket":{"driver":"s3","name":"example-audit","lock_mode":"compliance"},
 "logs":[{"kind":"audit","id":"main","origin":"audit.example.com/dev/example/audit/main","retention_days":400}],
 "products":["example"]}}}
EOF
cat > config/audit-catalogue.json <<'EOF'
{"kind":"AuditCatalogue","seq":1,"payload":{"default":{"release":"1.0.0","policy":1,"actions":["example.thing.create"],
 "schemas":[{"name":"defs.schema.json","json":"{\"$defs\":{}}"},
            {"name":"example.thing.create.schema.json","json":"{\"type\":\"object\"}"}]}}}
EOF

# A UUIDv7 and a time of now, and a record in canonical form (jq -cS sorts the members).
now=$(date +%s%3N)
id=$(printf '%08x-%04x-7000-8000-000000000000' $((now >> 16)) $((now & 65535)))
record=$(jq -cSnj --arg id "$id" --argjson now "$now" '{activity_id: 1, class_uid: 6003, status_id: 1, time: $now,
  actor: {user: {type_id: 3, uid: "key@dev"}},
  metadata: {uid: $id, event_code: "example.thing.create", log_name: "dev", product: {name: "example", version: "1.0.0"}}}')
payload=$(printf %s "$record" | base64 -w0)

printf '{"emitter":"key@dev","message":{"id":"%s","payload":"%s"}}\n' "$id" "$payload" |
  audit-writer try --project example --scope dev --config-dir config
```

## audit-writer verify

`audit-writer verify` checks a tiled log, the `audit` log or the `usage` log, from a copy of its files and the log's public verifier key. It opens no record and needs no network, no cloud credentials and no key service.

```text
audit-writer verify (--key VERIFIER_KEY | --key-file FILE) [--origin ORIGIN] DIRECTORY
```

It is the form that [`audit verify`](../docs/reference/audit-verify.md) has until the program `audit` exists. That page says what it checks and its closed reasons, and [the runbook](../docs/runbooks/verify-a-log.md) how to copy a log and get its key. The check is `internal/logverify`, which imports nothing of `internal/writerd`.

## Run the tests

```sh
devbox run -- just go-test
```

The tests read the shared vectors of `../emitter/vectors/`. They verify every log they write twice: with a verifier of their own, and with `internal/logverify`, the check of `audit-writer verify`. Neither shares code with the writer.

## audit-config

`audit-config` checks audit's configuration documents (records 0032 and [0041](../docs/decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md), [config kinds](../docs/reference/config-kinds.md)). It signs nothing: a document is a plain document, and trust in it is who may write its source. It is in this module because it makes the writer's own checks: the same check of a catalogue.

```text
audit-config render --kind KIND --in PAYLOAD --seq N [--out FILE] [--project NAME --scope NAME] [--previous DOCUMENT]
audit-config render --kind KIND --in DOCUMENT --document [--project NAME --scope NAME] [--previous DOCUMENT]
audit-config version
```

- **`render`** checks a payload by the loader's rules of its kind (`config.Decode`), an `AuditLog`'s project and scope when they are given, and a catalogue as a start of the writer reads it. It prints the kind, the `seq` and the SHA-384 of the payload in compact form, the digest the loader keeps. With `--out` it writes the plain document `{kind, seq, payload}` through a rename, with mode 0644, to be published to the source; a payload that is refused writes nothing.
- **`render --document`** checks a plain document that already exists: its form (the members `kind`, `seq` and `payload` and no other, the kind asked for, a `seq` that is a positive integer below 2^53) and then its payload, as the loader does. It writes nothing.
- **`render --previous DOCUMENT`** also checks that the document may take the place of the one named: its `seq` is higher, and an `AuditErasure` has every line of it ([0048](../docs/decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)). A host that starts holds no earlier document, so run it in the review of every change of an `AuditErasure`.
- **There is no `sign` and no `verify`.** They went with the signature ([0041](../docs/decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)); a pipeline that called them calls `render --out` and publishes the file.
- **The settings are flags.** The exit status is 0 on success, 1 on a failure, 2 on a usage error and 3 when a document or a payload is refused. An error names a path and a rule, never a value of the document.
- **Tests** never reach a network: a document that `render --out` writes loads in the writer's loader; a payload that does not fit its kind, another project or scope, a document with a member besides the three, a document of another kind and a `seq` of zero are refused; a `seq` that is not higher than the one of `--previous`, and a list of erased tenants that lacks a line of it, are refused; and `sign` and `verify` are unknown commands.
