# 0040. The emitter is a block

Status: accepted, 2026-12-15 (the maintainer's decisions on the pull request). The maintainer answered the record's questions on the pull request on 2026-12-15, each as recommended, in [The maintainer's choices](#the-maintainers-choices). Built in the pull request that adds it: the contract, the Go handler, the loader of the action table's file form and the kit. Not built: the process that serves it, which is quota's, and what is still under [Open](#open). It partly supersedes [0002](0002-pieces-and-holders.md) (the emitter's form for a process that is not in Go), whose Status line now says so, and it replaces REQ-AUDIT-012 with REQ-AUDIT-277.

## Context

- **The emitter is a library, and only a Go or Rust process can link it.** `github.com/truvity/audit/emitter` takes Go values: an `Event`, a `Table` made by `NewTable(rows, schemas)`, a `Mac` and a transport client ([0002](0002-pieces-and-holders.md), [emitters](../reference/emitters.md)). There is no proto for its calls and no file form for the action table. A product that is not in Go has no way to emit.
- **The maintainer decided on 2026-12-15 that one Go process serves both libraries.** [quota](https://github.com/truvity/quota) is building a sidecar for a product that is not in Go ([quota 0005](https://github.com/truvity/quota/blob/master/docs/decisions/0005-polyglot-sidecar.md), [quota 0007](https://github.com/truvity/quota/blob/master/docs/decisions/0007-quota-is-a-block.md)). The same sidecar serves quota's calls and audit's emit calls on one UNIX socket, behind atoom's socket guard, and the product's count-only usage events go through audit's Go emitter inside it. Its deployment shape is [quota's pull request 12](https://github.com/truvity/quota/pull/12), which marks two points `Open:` that belong here: the contract of the emit calls, and the action table's file form.
- **atoom has a shape for exactly this.** A block is a contract (proto and generated code) with a kit that tests it, one implementation in the language of its main host, dependencies passed in by the host, and the rules supplied by the host ([atoom 0008](https://github.com/truvity/atoom/blob/master/docs/decisions/0008-blocks.md), [atoom 0009](https://github.com/truvity/atoom/blob/master/docs/decisions/0009-connectrpc-in-process.md)). quota took it for its own calls, and this record copies its layout.
- **This repository already keeps a contract the same way.** `config/proto` holds the proto files of the configuration kinds, `config/gen` the generated code, committed, and `just gen` and `just gen-check` hold the two together.

## Decision

The maintainer decided the questions this record asked on 2026-12-15 ([The maintainer's choices](#the-maintainers-choices)); what is still open is under [Open](#open).

- **The emitter is a block in atoom's sense, in the module it is already in.** The contract is [`emitter/proto/audit/emitter/v1alpha1/emitter.proto`](../../emitter/proto/audit/emitter/v1alpha1/emitter.proto), the generated code is committed in `emitter/gen`, the handler is the package `emitter/emitterblock`, and the kit is the package `emitter/conformance`. One implementation, in Go. The page is [emitter block](../reference/emitter-block.md).
- **The service is `audit.emitter.v1alpha1.EmitterService`, one RPC for each call of the library, adding no meaning:**

  | RPC | Library call | Over a socket |
  |---|---|---|
  | `Emit` | `Emit` | Returns once the transport has accepted the message. A failure is counted as a lost fact. |
  | `EmitRequired` | `EmitRequired` | The call that fails its operation when it fails. Not counted. May carry usage. |
  | `EmitBlocking` | `EmitBlocking` | Returns when the transport holds the message durably, under the caller's deadline. It makes sense over a socket: the wait is the transport's, and the socket adds none of its own. May carry usage. |
  | `EmitBlockingBestEffort` | `EmitBlockingBestEffort` | Waits like `EmitBlocking`, and a failure is counted. Refuses usage. |
  | `BuildMessage` | `Message` | Builds the payload and the id without sending, for an outbox. |
  | `SendMessage` | `SendMessage(id, payload)` | Sends the stored bytes unchanged and waits for durability. Counts nothing. |

  `BuildMessage` is there because quota's design has the product store the prebuilt bytes in its outbox and its relay call `SendMessage` ([quota 0005](https://github.com/truvity/quota/blob/master/docs/decisions/0005-polyglot-sidecar.md)); a product that is not in Go cannot build canonical JSON, a schema check and a pseudonym itself. The maintainer kept it in the first contract ([choice 3](#the-maintainers-choices)).
- **The event mirrors `emitter.Event` field for field, with no new semantics.** `Action`, `Status`, `StatusCode`, `Tenant`, `Subject`, `Policy`, `ProductObject`, `Facts`, `Entity`, `Caller`, `Operation`, `SubjectBestEffort`, `Usage` and `MessageID` are the fields of `Event`, with `Subject`, `PolicyRef`, `Entity`, `Usage` and `Use` as the same structures. The handler defaults nothing: a field that is unset is the Go zero value, and the emitter refuses what it refuses. Three places need a choice, and each keeps the library's meaning:
  - **The product object is typed.** `Event.ProductObject` is a `map[string]any` of exactly five kinds of value: a string, a bool, an `int64` within 2^53-1, a list of strings and a nested object. The message has a `ProductValue` with those five, and a value with none set is refused by the emitter with the path of the member, as a Go `nil` is. `google.protobuf.Struct` was not used ([Roads not taken](#roads-not-taken)).
  - **The organisation of a usage part is `optional`.** Unset leaves it out of the usage events, and set and empty is refused ([0017](0017-the-organisation-of-a-usage-record-is-optional.md)), as a nil pointer and a pointer to `""` are in Go.
  - **An enum's zero value is "not set".** `Status` and `Decision` carry the Go values, so an unset status is the Go zero and is refused.
- **Refusals pass through, and the block adds a short closed list of its own.** The emitter's errors are already Connect errors with atoom's `Refusal` detail (a code, a reason and the path of the field), and they go out unchanged: `invalid_argument` with `schema`, `bound`, `meter` or `envelope`, `failed_precondition` with `message_id`, `call` or `keys`. The block adds `rule` (the host's rules refused, `permission_denied`), `upstream` (what the emitter calls failed with a Connect error that gave no reason: the code is kept, the text is not), `canceled`, `deadline` and `internal`. A failure of the transport keeps the code the transport gave, `unavailable` among them. No text of a cause reaches the caller: a dial error holds a path. The list is in the proto file, which is its one source.
- **The caller's identity is the socket guard's, and no request carries one.** The sidecar serves the contract on a UNIX socket behind atoom's socket guard, which admits a peer by its uid before a message is read. The request has no field for an identity, a token, a product or a component. The product, the release, the scope and the component of every record are the configuration of the process that serves the contract, and the action table is the one it loaded. The block asks the host's `Rules` before every call, with the operation, the action and the tenant, and the rules find the peer in the context (`socket.PeerFromContext`); there is no default, as in quota's block. A sidecar behind the guard uses `AllowAll`. `Event.Caller` is not the identity of the calling process: it is `src_endpoint.name`, a fact of the audited call that the library takes from its caller, and it is mirrored as it is.
- **The action table has a file form and a loader.**
  - **The form** is one JSON document that holds what `NewTable` takes: `version` (1), `rows` (name, component, class, activities, outcomes, meters, in the words of the table: an outcome is `success` or `failure`, a meter's kind is `count` or `gauge`), and `schemas` (the schema documents by file name, `defs.schema.json` among them). The page has the form with an example.
  - **The loader** is `emitterblock.LoadTable(path)` and `ParseTable(reader)`. It reads strictly: an unknown member, a key twice in one object at any depth, another version, a word that is not a word of the table, data after the document and a file larger than 8 MiB are refused, and so is whatever `NewTable` refuses (a row with no schema, a meter declared two ways, a schema that breaks the policy of [0004](0004-the-record-format.md)).
  - **A sidecar loads the table once, at its start,** and a table that does not load stops the start. The table is fixed for the life of the process, as quota's Plans are. There is no reload.
  - **It is the generated table, not the product's source.** The file holds rows and the schemas the generator makes from the product's table ([action table and catalogue](../reference/action-table-and-catalogue.md)). The loader runs no generator.
- **A secret comes from a file path, never inline.** Whatever a sidecar needs that is secret, such as the credential for the host of the pseudonym key, is read from a file that the flag names, and no flag, argument or environment variable holds the secret itself. The `Mac` of a pseudonym is the host's: the emitter holds no key ([0011](0011-evidence-encryption-and-pseudonyms.md)). Count-only usage needs none: a usage event carries no pseudonym ([0006](0006-the-usage-class.md)), and an event that names a subject on a process with no key host is refused with `failed_precondition`, reason `keys`, as in a library with no `Pseudonyms`. How a sidecar reaches the key host is not built here (Open).
- **A request is bounded.** The handler's default is a read limit of 4 MiB, above the largest message the emitter takes (a record of 16 KiB and 64 usage events of 16 KiB), so that a peer cannot make the process read an unbounded body. A host's own handler options replace it.
- **The Rust twin is out of scope.** The Rust crate stays a library that a Rust process links, and there is no Rust block and no second implementation of the service. Two implementations would need the kit to hold them together, for one consumer that is not in Go.

## Built and planned

- **Built, in the pull request that proposes this record:** the proto file and its generated Go code (`just gen` and `just gen-check`, `buf lint`); the handler `emitterblock` with its `Rules`, `InProcess` and `Handler`; `LoadTable` and `ParseTable` with the file form; the kit `conformance`, which holds the service to the library by building each event twice, as a message and as a Go value, and comparing the bytes that reach the transport and the refusals that come back; and the tests, with the kit run in-process and over a UNIX socket, and with the race detector.
- **Planned, not built here:**
  - the sidecar, a `main` in quota's repository that mounts the handler on the socket beside quota's ([quota's pull request](https://github.com/truvity/quota/pull/12));
  - the table file made by the generator when it moves here ([action table and catalogue](../reference/action-table-and-catalogue.md));
  - the way the sidecar reaches the key host for a subject;
  - a generated client for the first language that is not Go, made by that product from the proto at a release tag;
  - the requirement rows of the block's behaviour, written with the sidecar; REQ-AUDIT-277 is the one row this record changes.

## Consequences

- **The library stays the one place that decides.** The handler maps and calls. A change to what the emitter checks is a change to the library, and the kit's comparison with the library catches a handler that drifts.
- **The module the sidecar imports is `github.com/truvity/audit/emitter`, at the tag `emitter/vX.Y.Z` of the release that carries the block, `emitter/v0.26.0`** ([releasing](../release.md): one version for the repository; the maintainer chose the number). Its packages are `emitter/emitterblock` and `emitter/conformance`, and the generated Go client is `emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect`.
- **The emitter module's `go.mod` gains atoom's `socket` and `golang.org/x/sys`,** for the in-memory transport of `InProcess`, and a Go tool line for `protoc-gen-connect-go`. A process that links only package `emitter` compiles none of it. The maintainer decided that is no reason for a module of its own ([choice 2](#the-maintainers-choices)).
- **The count of lost facts lives in the process that serves the contract.** [0005](0005-the-security-class.md) counts a best-effort fact the emitter failed to deliver, while its process lives. For a product that is not in Go that process is the sidecar: a sidecar restart loses a total that no record has reported, as a product restart does today, and the product sees its failed `Emit` as an error and logs it.
- **A repeat of a call is a new message unless the caller gives the id.** A client may repeat a unary call whose reply it lost. Without `message_id` the emitter makes a fresh id for each call, and the writer, which stores an id once, stores two messages ([0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)). A caller that retries passes the id of the first attempt, made when the message is built ([0035](0035-the-message-id-is-made-when-the-message-is-built.md)).
- **The guard decides who may emit, not what.** A peer the guard admits may state any caller, operation and fact, as the code of a product linking the library may. The sidecar's component is on every record it writes, so records of a product that is not in Go name the sidecar's configured component and not a container of the pod.
- **What this pull request changes outside the new files:** the Status line of 0002, the row REQ-AUDIT-012 and its replacement REQ-AUDIT-277, and the tables of the READMEs. No other record text changes.

### Records this changes

The changes follow [the rule](README.md#the-rule-a-clean-rewrite-once-then-append-only): a Status line, and a withdrawn row that stays.

- **[0002](0002-pieces-and-holders.md):** the table says the emitter is "a library inside the emitting process, configured by that process", the text says it "is not a process", and the consequences say it "has no process to run". For a product that is not in Go the emitter runs in a Go process beside the product, served by this contract. Its Status line now says `Partly superseded by [0040](0040-the-emitter-is-a-block.md): the emitter's form for a process that is not in Go.` The text of 0002 is not edited.
- **REQ-AUDIT-012** (the emitter MUST be a library inside each application) is withdrawn, with `superseded_by: REQ-AUDIT-277`, and not deleted. REQ-AUDIT-277 says the emitter MUST be the library inside each application, or the same library behind the emitter block in a sidecar of that application's pod.
- **[0005](0005-the-security-class.md), [0011](0011-evidence-encryption-and-pseudonyms.md) and [0016](0016-distribution-and-the-lambda-shape.md)** stand. The count of lost facts, the `Mac` and the emitter as a Go module and a Rust crate are as they were; the block is a package of the Go module.

## Roads not taken

- **A Rust implementation of the service.** The Rust crate would serve the same contract, with the kit holding it to the Go one. Two implementations of rules as subtle as canonical JSON, the pseudonym input and the usage envelope, for a consumer that does not need Rust: quota's maintainer decided for a Go sidecar for the same reason.
- **A module of its own for the block, as atoom has one for each block.** The module `emitterblock` would carry its own tag and keep `socket` out of the emitter's `go.mod`. It costs a second tag and a second version to pin for a package that moves with the library, and quota's [0007](https://github.com/truvity/quota/blob/master/docs/decisions/0007-quota-is-a-block.md) took one module for the same reason. The maintainer decided for one module ([choice 2](#the-maintainers-choices)).
- **`google.protobuf.Struct` for the product object.** Numbers are doubles, so an integer and a float cannot be told apart, and the product object takes integers only; a list can hold anything, and the object takes a list of strings only. The message would express values that the emitter has to refuse, with the refusal far from the cause. A typed value says what the library takes.
- **A product that builds the record itself and calls atoom's transport port.** The port carries built messages, so the product would write canonical JSON, the schema check, the pseudonym and the usage envelope in its own language: the twin that [quota's 0005](https://github.com/truvity/quota/blob/master/docs/decisions/0005-polyglot-sidecar.md) rejected. `SendMessage` and `BuildMessage` keep the building in the one place.
- **An identity, a token or a product name in the request.** The guard has already decided who is calling, and a field would be a second answer to the same question that can disagree with the first. The names of a record are the configuration of the process, as they are in the library.
- **One RPC with a mode.** `Emit(mode)` would hide the difference between a fact that is lost when it fails and one that fails its operation, which the Go call names. One RPC for each call keeps the contract the same as the library's.
- **The product's source table, in YAML, as the file the sidecar reads.** The sidecar would run the generator to make the schemas, and the generator moves here with its own options still to write ([action table and catalogue](../reference/action-table-and-catalogue.md)). The file holds what the generator made.
- **A directory of schema files beside a file of rows.** It matches how the catalogue's schemas are published, but it is several files to mount, and a table that is read from several files can be read half-changed. One document is read once, whole.

## The maintainer's choices

The record asked seven questions. The maintainer decided five of them on the pull request on 2026-12-15, each as recommended, and the other two stay open.

| No. | Question | Decided |
|---|---|---|
| 1 | Is the record accepted, with 0002 partly superseded and REQ-AUDIT-012 replaced? | **Accepted.** 0002's Status line says `Partly superseded by 0040`, and REQ-AUDIT-012 is withdrawn and replaced by REQ-AUDIT-277. |
| 2 | Does the block stay in the `emitter` module, and which release carries it? | **It stays in the `emitter` module.** The release that carries it is `v0.26.0`, so the sidecar pins `emitter/v0.26.0`. The recommendation to move it only if a consumer of package `emitter` alone objects stands. |
| 3 | Does `BuildMessage` belong in the first contract? | **Yes.** The cost is one mapping, and the outbox is what 0034 built `SendMessage` for. |
| 4 | Who makes the clients for languages other than Go? | **Each product,** generated from the proto at a release tag. audit publishes none. |
| 5 | Does a sidecar need rules beyond the guard? | **No.** A sidecar behind the guard uses `AllowAll`, and the rules hook stays in the handler for later. |

The options that were weighed are in Roads not taken above, and each choice is the one recommended.

## Open

- **Open: how a sidecar reaches the host of the pseudonym key, and whether a product that is not in Go names a subject at all.** Nothing of it is built, and a count-only product needs none. When it is built, a credential is read from a file path.
- **Open: whether the table file is what the generator emits when it moves here, or is cut from the signed `AuditCatalogue`,** whose `table` member is planned ([action table and catalogue](../reference/action-table-and-catalogue.md)). Until then the product's CI writes the file from the rows and schemas it generates.
