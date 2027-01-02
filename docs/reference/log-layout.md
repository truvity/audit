# Log layout and checkpoints

The decisions are in [0008](../decisions/0008-the-log.md) and [0009](../decisions/0009-witnesses-and-verification.md). A log is a C2SP [`tlog-tiles`](https://c2sp.org/tlog-tiles) log. Its entry bundles, its hash tiles and its `checkpoint` object are the standard ones, written and read by libraries. Three parts are audit's own: the layout of the prefix, `checkpoints/<size>`, and the pointers `state/writer-state` and `quarantine/<sha384>`.

## The bucket of a project

One bucket for each project, one prefix for each log kind.

| Prefix | Holds | Written by |
|---|---|---|
| `audit/<log>/` | The security log | The project's writer |
| `usage/<log>/` | The usage log | The project's writer |
| `billing/` | The product's billing log, if it keeps one there | The product. No audit piece writes it. |
| `state/writer-state` | The writer's state: a pointer, replaced by a conditional put. It registers the positions of both logs in one put ([writer state](writer-state.md)). | The writer |
| `state/seen/<hour>-<digest>` | Write-once segments of remembered record ids ([writer state](writer-state.md)) | The writer |
| `quarantine/<sha384>` | A message the writer refused, kept whole, sealed under the evidence key of its tenant (the scope's own when its record names none, when none can be read or when it names two, and then the report names no tenant, [0025](../decisions/0025-a-record-with-no-tenant.md)). A record that does not parse as one (a duplicate key, a float, a break in the JSON) is read as far as the JSON goes; what cannot be read so far stays under the scope's own key. A message of more than 1 MiB, one seal's limit, is sealed in parts: the report lists them in order and holds no envelope. Of a tenant whose `evidence` keys are erased nothing is kept: the report says `"content": "erased"` and holds the digest ([0048](../decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)). | The writer |
| `quarantine/parts/<sha384>/<n>` | The envelope of part `n` (from 0) of a refused message of more than 1 MiB, sealed at the address of the message followed by `/<n>`. The parts joined in order are the message. | The writer |

`<log>` names one log. A writer without a lease, such as one per node on a board, keeps one log per instance. Under a lease the replicas of a project write one log, one at a time ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#one-active-replica-by-lease)), and the paths do not change.

## Inside a log prefix

The prefix is `<kind>/<log>/`. Below it are the paths of `tlog-tiles`, and audit's `checkpoints/`.

| Object | Holds | Written |
|---|---|---|
| Entry bundles | The entries, in bundles of 256 | Once, create-if-absent. A partial bundle is also created once, under its own name. |
| Hash tiles | The tree hashes by level | Once, create-if-absent |
| `checkpoint` | The newest checkpoint. A convenience pointer. | Replaced by a conditional put where the store supports it |
| `checkpoints/<size>` | Every checkpoint the writer ever signed, by tree size | Once, create-if-absent |

The origin line of a checkpoint is `<host>/<scope>/<project>/<kind>/<log>`.

## A checkpoint

A checkpoint is a C2SP [signed note](https://c2sp.org/signed-note) of signature type 0x02 (ECDSA over SHA-256, key curve P-256), whose text is a [tlog-checkpoint](https://c2sp.org/tlog-checkpoint): the origin line, the size and the root hash. A reader accepts the extension lines that the specification allows. A witness adds a [cosignature](https://c2sp.org/tlog-cosignature) line.

**The epoch line.** A writer under a lease adds one extension line, `epoch <n>`: the epoch of its lease ([writer state](writer-state.md#the-lease-and-its-epoch)), in decimal with no leading zero. A writer without a lease writes no extension line, so its checkpoints are the bytes they were before the lease. The log's signature covers the line. Readers treat it as follows:

- `golang.org/x/mod/sumdb/note`, the reference verifier of the signed-note standard and the test verifier open such a checkpoint.
- The C2SP checkpoint parsers of `filippo.io/torchwood` and `github.com/transparency-dev/formats` accept it and return it as the extension.
- `golang.org/x/mod/sumdb/tlog.ParseTree` is no checkpoint parser. It reads only the go.sum tree format, whose first line is fixed, so it refuses every checkpoint of audit, with or without the line, and ignores the lines after the hash.
- A witness's cosignature differs by key. An Ed25519 cosignature (`cosignature/v1`) signs the whole checkpoint text, the epoch line included. torchwood's ML-DSA-44 cosigner (`subtree/v1`) refuses a checkpoint with an extension line, so it cannot cosign a log under a lease.

**Open:** an ML-DSA-44 witness (torchwood) refuses checkpoints with extension lines, so a leased log is cosigned by Ed25519 witnesses until the subtree format accepts them; decided at plan step 5 ([plan](../plan.md#5-the-witness), [0009](../decisions/0009-witnesses-and-verification.md), the maintainer's choice of 2026-11-30). The writer reads back its own epoch line and refuses any other extension. The epoch is never in a path: `checkpoints/<size>` keeps its name, so two writers of different epochs still collide on one name.

```text
example.com/dev/example-a/audit/main
3
<root hash, base64>
epoch 2
```

The key ID of a type 0x02 key is the first four octets of the SHA-256 of the DER `SubjectPublicKeyInfo`. The verifier key is `name+hex(key ID)+base64(0x02 || SubjectPublicKeyInfo)`.

## Checkpoint history

The `checkpoint` object is rewritten with every batch, so it shows only the newest state. `checkpoints/<size>` keeps every checkpoint, so that a verifier can check that the log only grew.

- **One object for each checkpoint, at `<prefix>checkpoints/<size>`.** `<size>` is the tree size of the checkpoint it holds.
- **The name is a size in the strict decimal form:** `0`, or a digit `1` to `9` followed by at most 18 digits, and at most 2^63 - 1. A sign, a leading zero, a space, a non-ASCII digit or any other character makes the name wrong.
- **The content is a signed note** signed with the log key, whose text is a tlog-checkpoint of the same log. The size in the text is the size in the name.
- **It is created once and never changed,** after the tiles and before the writer's state. A crash that leaves a checkpoint without its state is finished by the next start, which reads the checkpoint it finds, checks its signature and root, and uses it.
- **The `checkpoint` object is a convenience copy of the newest one.** A verifier does not trust it on its own: it is one more checkpoint of the history, and the largest size wins.

### What a reader checks

A reader refuses the log with a closed reason:

| Reason (suffix of the file's path) | Meaning |
|---|---|
| `.name` | The name is not a size in the strict form, or the entry is a directory |
| `.length` | The file is longer than the limit |
| `.signature` | The note does not open with the log key |
| `.format` | The text is not a tlog-checkpoint with a non-empty origin |
| `.size` | The size in the text is not the size in the name |
| `.origin` | The origin differs from the one in the `checkpoint` object, or from the one the auditor gave |
| `.fork` | Two checkpoints of one size name different roots |
| `.inconsistent` | The root of the checkpoint is not the tree hash of the first `<size>` entries, computed from the tiles |

An absent directory is an empty history. The tiles are checked against the newest checkpoint, and each older checkpoint against the tiles, so a history that does not lead to the newest root is refused. A repeated signature line of the log key is checked on every line, and the note is refused if any fails: the note library checks only the first.

**The same log always gives the same refusal.** A name that is not a size is reported first, the smallest in byte order if there are several. Then the files are read in ascending order of size, and the first that fails is reported.

### Limits

**The count of files has no limit.** The writer makes one checkpoint for each sealed batch for the life of the log. A busy log holds one every 5 seconds (17,280 a day) up to 51 messages a second, and more above that, up to the rate the log key can sign. A compliance lock forbids deleting any of them. A count limit would make a healthy log fail to verify one day, so the reader streams: it lists the directory in batches of 1,024 names, keeps the sizes (8 octets each) and reads one file at a time, in ascending order.

| Limit | Value | Why |
|---|---|---|
| Name | 19 octets | The digits of the largest size, 2^63 - 1 |
| File | 1,048,576 octets | A checkpoint is a few hundred octets |

The memory of a verification grows with the number of checkpoints (8 octets each) and with nothing else. Its time grows with it too, because each checkpoint is checked against the tiles.

### Tests

- **The format keeps its bytes.** A log written by an earlier writer is verified by the current reader, and a test builds a signed note with a fixed signature and compares it byte by byte.
- **An independent reader.** The reference implementation that signed-note names for type 0x02 (`github.com/transparency-dev/formats`) opens every checkpoint the writer makes and parses its text with its own parser.
- **Fuzz targets** for the checkpoint text, the name and a directory with one file of any name and content. Each asserts that nothing panics and that what is accepted is well formed.
- **A test for each refusal reason,** for the unbounded count (a history that needs more than two reads of the directory), for the order of refusals, and for the repeated signature line.

## Built and planned

Built: the layout of both log kinds, the checkpoint history and the writer's reader of it, and the epoch line of a writer under a lease, in the writer, which moved here from sluis with its tests ([writer/](../../writer/README.md)). The writer writes the usage log under `usage/<log>/` with the same objects, an origin of its own and the same log key, and only for a batch that took a usage event or voids held ones ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)) ([0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)); the test of the earlier writer's bytes reads checkpoints that sluis's writer made. sluis's `sluis audit verify` reads the same layout. The layout on S3 is built too (`audit-writer --blob-s3`). Planned: the cosignature lines, and audit's own `audit verify` ([plan](../plan.md) step 4), in whose place `audit-writer verify` stands until then ([`audit verify`](audit-verify.md)).
