# config

The Go module `github.com/truvity/audit/config`: audit's four configuration kinds and their loader ([0015](../docs/decisions/0015-configuration-kinds.md), [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7), [0023](../docs/decisions/0023-the-fields-of-the-configuration-kinds.md)). The fields and their rules are in [config kinds](../docs/reference/config-kinds.md).

| | |
| --- | --- |
| The kinds | `proto/audit/config/v1alpha1/config.proto`: `AuditLog`, `AuditCatalogue`, `AuditWitnesses`, `Meter`. The Go code is in `gen/`, made by `just gen` (buf and protoc-gen-go from devbox) and checked by `just gen-check`. |
| The source | `OpenSource(SourceOptions{ConfigDir: dir})` links atoom's Go `source/file` (`--config-dir`), `OpenSource(SourceOptions{AppConfig: "APP/ENV", AppConfigAPI: client})` links atoom's Go `source/appconfig` (`--source-appconfig`); exactly one, or `ErrSource`. Both run in the process, on atoom's in-process transport. |
| The loader | `New(ctx, Options{Source, Publishers, Kinds, Optional, Project, Scope, Check, OnReload})` is the cold start, and fails without a valid set. `Loader.Current()` is the `*Set` in force: `AuditLog()`, `AuditCatalogue()`, `AuditWitnesses()`, `Meters()` and `Document(kind)` (seq, digest, signers). `Loader.Reload(ctx)` is one pass; `Loader.Run(ctx)` follows the source (`NOTIFY`, `POLL` or `NONE`). |
| `Decode` | `Decode(kind, payload)` checks a payload by the rules of its kind, as a pass does, and returns a `*Set` that holds it alone. It verifies no signature: `audit-config` checks a payload with it before it is signed ([writer/](../writer/README.md#audit-config)). |
| What it refuses | A document that atoom's `policy.VerifyDocument` refuses for its kind under the publisher pins, a lower `seq` (`policy.ErrOlder`), the same `seq` with another payload (`policy.ErrConflict`), a payload that does not fit its kind (`*Invalid`, which names the kind, item, field and rule and never a value), an `AuditLog` of another project or scope, witnesses of a log the `AuditLog` lacks, and a set that the host's `Check` refuses. |
| Reloads | A pass applies every changed document together or none of them; a refused or unavailable pass keeps the set in force. `OnReload` is told the outcome of the start and of every pass that is not `Unchanged`: the host's record of a reload, and its signal to take the new set. |

Options.Kinds defaults to `AuditLog` and `AuditCatalogue`. A kind in `Options.Optional` may be absent: one that is not served and was never in force is left out of the set, and one in force that goes missing makes the pass `Unavailable`. `audit-writer` reads `Meter` as optional and requires it when its `AuditLog` declares a usage log. The writer compiles the catalogue's schemas in its `Check`, so a catalogue that does not compile is refused like any other document.

Dependencies: atoom's `policy`, `source`, `source/file`, `source/appconfig` and `socket` (v0.12.0), `connectrpc.com/connect` and `google.golang.org/protobuf`.
