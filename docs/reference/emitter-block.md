# Emitter block

This page describes the emitter service, with which a process that is not in Go sends records through a Go process that serves it.

The decision is in [0040](../decisions/0040-the-emitter-is-a-block.md). The emitter ([emitters](emitters.md)) is a Go library. The block is the same emitter behind a Connect service, so that a process that is not in Go emits through a Go process that serves it on a UNIX socket. The service adds no meaning to the library's calls.

**Planned** ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)): `audit-receiver`, built in this repository, serves this contract over TLS with a workload token. It is then the normal way for every product, Go included, and what this page says about a UNIX socket is the released form. A product that reports through a helper in its pod may do so until it moves.

| Part | Where |
|---|---|
| The contract | [`emitter/proto/audit/emitter/v1alpha1/emitter.proto`](../../emitter/proto/audit/emitter/v1alpha1/emitter.proto): the service, the messages and the refusals, which are listed in its header |
| The generated Go code | `emitter/gen`, made by `just gen` from `emitter/buf.gen.yaml` and held by `just gen-check` |
| The handler | package `emitter/emitterblock` |
| The kit | package `emitter/conformance` |
| The module | `github.com/truvity/audit/emitter`, tagged `emitter/vX.Y.Z` with the one version of the repository ([releasing](../release.md)) |

## The calls

`audit.emitter.v1alpha1.EmitterService`. Each RPC is the call of the library with the same name, with the same checks, the same refusals and the same transport behind it.

| RPC | Library call | Waits for | A failure is | Usage part |
|---|---|---|---|---|
| `Emit` | `Emit` | the transport to accept the message | a lost fact, counted ([0005](../decisions/0005-the-security-class.md)) | refused |
| `EmitRequired` | `EmitRequired` | the transport to accept it, and to hold it durably when it has usage | the caller's to act on, not counted | allowed |
| `EmitBlocking` | `EmitBlocking` | the transport to hold the message durably | not counted | allowed |
| `EmitBlockingBestEffort` | `EmitBlockingBestEffort` | the transport to hold it durably | a lost fact, counted | refused |
| `BuildMessage` | `Message` | nothing: builds the payload and the id, sends nothing | | allowed |
| `SendMessage` | `SendMessage` | the transport to hold the bytes durably | not counted | in the payload |

A fact that is counted as lost [may still be stored](emitters.md#the-three-calls). The wait of a blocking call is the transport's, bounded by the deadline of the caller. A call that is repeated is a new message unless the event carries `message_id` ([when a call ends without an answer](emitters.md#when-a-call-ends-without-an-answer)).

## The event

The message `Event` is `emitter.Event`, field for field. A field that is unset is the Go zero value, and the emitter refuses what it refuses; of the event's values the handler checks and defaults nothing. A field that it does not know it [refuses](#refusals).

| Message field | Go | Note |
|---|---|---|
| `action` | `Action` | name, class, activity, activity name |
| `status` | `Status` | `STATUS_SUCCESS` is 1 and `STATUS_FAILURE` is 2; unspecified is refused |
| `status_code`, `tenant`, `facts`, `caller`, `operation`, `subject_best_effort`, `message_id` | the field of the same name | `caller` is `src_endpoint.name` of an API Activity action, the source of the fact and not the identity of the calling process |
| `occurred_at` | `OccurredAt` | a `google.protobuf.Timestamp`, unset for the emitter's clock; only with `message_id` ([an event that says when it occurred](emitters.md#an-event-that-says-when-it-occurred)). The record holds whole milliseconds |
| `original_id` | `OriginalID` | on a repair, the message id of the row that was too old to be sent, or whose content a person had to correct ([a repair](emitters.md#a-repair-names-the-message-it-stands-for)); empty otherwise |
| `correlation_id` | `CorrelationID` | `metadata.correlation_uid`: set, it wins over the id of the call; two records of one action carry the same one ([the correlation id](emitters.md#the-correlation-id)) |
| `release` | `Release` | the release that did the action; empty for the release of the serving process's configuration ([the release of an event](emitters.md#the-release-of-an-event-and-a-callers-count-of-lost-facts)) |
| `caller_lost` | `CallerLost` | the caller's own count of lost facts: `process`, `total`, `since` in Unix milliseconds; unset for none. `BuildMessage` refuses it |
| `subject`, `policy`, `entity` | `Subject`, `Policy`, `Entity` | unset is nil; `decision` of a policy is `DECISION_UNSPECIFIED` (none), allowed or denied |
| `subject.value`, `subject.pseudonym` | `Value`, `Pseudonym` | exactly one: the identifier, or a [ready pseudonym](emitters.md#a-ready-pseudonym), which needs no pseudonym key host at the serving process |
| `product_object` | `ProductObject` | a `ProductValue` is a string, a bool, an `int64`, a list of strings or a nested object; one with nothing set is refused with the path of its member |
| `usage` | `Usage` | `organization_id` is `optional`: unset leaves it out, set and empty is refused ([0017](../decisions/0017-the-organisation-of-a-usage-record-is-optional.md)) |

Nothing in a request names the caller, the product, the scope or the component. The caller is the one atoom's socket guard admitted, by its uid, or, where the host [serves many callers](#many-callers), the one its interceptor put into the context. The product, the scope and the component are the configuration of the process that serves the service, and the action table is the one it loaded. The release is that configuration's too, unless the event names its own; a process that is configured with none (`Config.NoRelease`) refuses an event without one.

## Many callers

**This section comes with the next release,** and so does everything on this page that names many callers, `RequireMessageID` or the reason `erased`.

A host may give, instead of one `Options.Emitter`, the function `Options.EmitterFor`, which returns the emitter of the caller from the context of the call ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md), "Who calls"). Exactly one of the two is given. The host knows its caller (by a token or a peer), builds one emitter for each component at its start and returns the same one each time, because an emitter holds the counts of lost facts. `Rules` is asked first, then the function, on each of the six calls. An error of the function, or no emitter, refuses the call (`permission_denied`, reason `caller`), and the error's text reaches nobody.

With `EmitterFor` the block also holds a caller to its own emitter:

| What | Refusal (`permission_denied`, reason `rule`) |
|---|---|
| An event of an action whose table row names another component | path `action`. For `Emit` and `EmitBlockingBestEffort` the fact is counted as lost |
| `SendMessage` of a record whose scope, product, actor, application or service, product object or action is not the emitter's | the member of the record: `metadata.log_name`, `metadata.product.name`, `actor.user.uid`, `application.name`, `service.name`, `unmapped`, `metadata.event_code` |
| `SendMessage` with a usage event whose `source` is another component | path `usage.source` |

`SendMessage` first checks what the library checks (the frame, the schema of the action and the age of the id), and sends the bytes that it was given. A record whose actor is a [verified or an unverified caller](record-format.md#a-verified-workload-caller) names no component, so it is refused: no event of this service can make one. A host with one `Emitter` checks neither the row's component nor the names in a stored message, as before.

`Options.RequireMessageID` refuses a call whose event has a usage part and no `message_id` (`failed_precondition`, reason `message_id`, path `message_id`). It holds for all five calls that take an event, `BuildMessage` included: without the caller's id, a repeat of the whole step is a second message, and the use is billed twice. An event without usage may come without an id.

A host whose callers each name their release configures every emitter with none (`Config.NoRelease`).

Planned ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)): the program `audit-receiver`, which knows a network caller by its token and takes the component from a reviewed list.

## Refusals

A refusal is a Connect error with the `atoom.common.v1alpha1.Refusal` detail: a reason and the path of the field at fault, never a value. The emitter's own refusals go out as the library gives them, and the [header of the contract](../../emitter/proto/audit/emitter/v1alpha1/emitter.proto) lists them all. These are the service's own:

| Code | Reason | When |
|---|---|---|
| `invalid_argument` | `unknown_field` | the request holds, at any depth, a field that the serving process does not know, or a word or number that an enum of it does not have. The path names the nearest declared parent, such as `event` or `event.usage.uses[1]`, is empty at the top of the request, and ends with `*` for what is in a value of a map. It never holds the unknown name or number. It comes before the host's rules, and nothing is sent or counted |
| `permission_denied` | `rule` | the host's rules refused the call, or, with [many callers](#many-callers), what it carries is not the caller's own |
| `permission_denied` | `caller` | with [many callers](#many-callers), there is no emitter for the caller |
| `failed_precondition` | `message_id` | with `RequireMessageID`, a usage part comes without a `message_id` |
| the cause's | `upstream` | what the emitter calls failed with a Connect error that gave no reason |
| `canceled` | `canceled` | the caller went away |
| `deadline_exceeded` | `deadline` | the caller's deadline passed |
| `internal` | `internal` | a fault of the host that is not a Connect error |

**Planned** ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)), of `audit-receiver` alone: `permission_denied` with `erased` (path `subject`) when the pseudonym keys of the subject's tenant are erased ([0048](../decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)). The event can never be recorded with that subject, so the row is wrong.

Two refusals of [record 0050](../decisions/0050-when-a-product-may-use-an-outbox.md) are the emitter's own. `SendMessage` refuses a message more than 13 days old (`failed_precondition`, `too_old`, `message_id.time`), and an `original_id` that is not a canonical UUIDv7 older than the message id is refused (`failed_precondition`, `original_id`). A serving process that does not know `original_id` refuses it as `unknown_field`, so it is upgraded before the client.

Because the service refuses what it does not know, a product updates the helper (the process that serves the contract) before the client.

## What a stored row does after a refusal

A product that stores rows and sends them later decides by the reason of a refusal (record 0052). The list is [`refusal-kind-vectors.json`](../../emitter/vectors/refusal-kind-vectors.json); a new reason is not added without its line, and the tests of both languages hold the [header of the contract](../../emitter/proto/audit/emitter/v1alpha1/emitter.proto) to it. `RefusalKindOf` (Go) and `refusal_kind` (Rust) give the kind of an error.

| Kind | Reasons | What the product does |
|---|---|---|
| `row_wrong` | `bound`, `envelope`, `message_id`, `too_old`, `original_id`, `erased`, `occurred_at` with the path `occurred_at.past`, and `schema` with any path but `action` and `release` | marks the row, raises an alert, goes on with the others |
| `row_waits` | `unknown_field`, `meter`, `schema` with the path `action` or `release`, `occurred_at` otherwise, `keys` with any code but `unavailable`, `call`, `rule`, and every reason that it does not know | keeps the row unsent, raises an alert at once, goes on with the others, tries this one again every hour |
| `all_rows_wait` | `token`, `caller`, `importing`, `keys` with `unavailable`; without a reason, every code but the five of `no_answer` | stops sending, raises an alert at once, tries one row again every 5 minutes |
| `no_answer` | `upstream`, `deadline`, `canceled`, `internal`, `schema` with the code `internal`; without a reason, `unavailable`, `deadline_exceeded`, `unknown`, `canceled` and `internal` | sends the same row again, soon, and raises an alert when that goes on |

An error without a reason is not an answer of the service. `unknown` may be a broken connection, an HTTP 500 or a wrong address, so the row is repeated and an alert is raised when it goes on. `canceled` and `internal` are among them because a client can give them for a broken connection: connect-go gives `canceled` for a connection that was reset, and `internal` for an HTTP/2 stream that was reset.

After `no_answer` the product does not know whether the record is stored: [when a call ends without an answer](emitters.md#when-a-call-ends-without-an-answer) says what that means, for a required call too.

A client reads its token again and repeats once after `unauthenticated` before it acts on the kind. A required call has no row: any refusal fails its action.

## The action table as a file

`emitterblock.LoadTable(path)` and `emitterblock.ParseTable(reader)` read the file form of an action table and return `emitter.NewTable` of it. A sidecar loads it once at its start; a file that does not load stops the start. It is the table the generator made, with the schemas, and not the product's source table ([action table and catalogue](action-table-and-catalogue.md)).

```json
{
  "version": 1,
  "rows": [
    {
      "name": "example.read",
      "component": "reader",
      "class": 6003,
      "activities": [{"id": 99, "name": "Read"}],
      "outcomes": ["success", "failure"],
      "meters": [
        {"name": "example.requests", "unit": "requests", "kind": "count"},
        {"name": "example.depth", "unit": "items", "kind": "gauge", "combine": "last", "outcomes": ["success", "failure"]}
      ]
    }
  ],
  "schemas": {
    "defs.schema.json": {},
    "example.read.schema.json": {"type": "object"}
  }
}
```

| Member | Holds |
|---|---|
| `version` | 1. Another version is refused. |
| `rows` | The rows of `emitter.Row`: `name`, `component`, `class`, `activities` (`id`, and `name` for activity 99), `outcomes` (`success`, `failure`), and `meters` where the action is metered |
| a meter | `name`, `unit`, `kind` (`count` or `gauge`), `combine` (`avg`, `max` or `last` for a gauge), `outcomes` (success alone when none), `retired` ([0007](../decisions/0007-meters.md)) |
| `schemas` | The schema documents by file name: `defs.schema.json` and one `<action>.schema.json` for each row, under the policy of [0004](../decisions/0004-the-record-format.md) |

The loader reads strictly: an unknown member, a key twice in one object at any depth, a word that is not a word of the table, data after the document and a file larger than 8 MiB are refused, and so is whatever `NewTable` refuses. An error names the member and never holds a value.

A secret is never in this file or in a flag: where a sidecar needs one, such as the credential for the host of a pseudonym key, the flag names a file that holds it.

## Serving it

```go
table, err := emitterblock.LoadTable("/etc/audit/table.json")
e, err := emitter.New(emitter.Config{Product: "example", Release: "1.4.0", Scope: "prod", Component: "billing", Table: table, Transport: tr})
b, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: emitterblock.AllowAll()})
path, h := b.Handler() // mount on the socket's mux, behind atoom's socket guard
client, stop := b.InProcess() // or the generated client over atoom's in-memory transport
```

`Rules` is required and has no default. It is asked before every call with the operation, the action and the tenant, and finds the peer in the context. A sidecar behind the guard uses `AllowAll`. The handler reads at most `MaxRequestBytes` (4 MiB) of a request.

## The kit

`emitter/conformance` holds the service to the library. A host starts the block with the kit's configuration (`conformance.Config`, `Rules`, and a `Sink` as the transport) and calls `conformance.Run` with a client. For each case the kit builds an event twice, as a message and as a Go value, and checks that the message that reaches the transport is the one the library builds, with the same blocking flag, and that a refusal has the code, the reason and the field path the library gives. The cases cover each call, every field, the usage part, the organisation, the types of the product object, the refusals, `BuildMessage` with `SendMessage`, the age of a stored message, a repair with its `original_id`, a ready pseudonym, the release of an event, a caller's count of lost facts, a correlation id of the event's own, the time of an action, the count of lost facts, the host's rules, and the [refusal of an unknown field](#refusals).

A server of [many callers](#many-callers) is started a second time for `Target.Callers`: two callers with an emitter of `conformance.CallerConfig` each (the components `kit` and `kit-other`, no release), `RequireMessageID`, and a client of a caller that it does not list. The cases then cover each caller's own component on every call, the unlisted caller, an event with no release, a use without an id, another component's action, a stored message of another component, product or scope, and both callers at once. Without `Target.Callers` those cases write a line `note` that says they did not check.

A generated client cannot send an unknown field in every form: it never writes a JSON name that its message does not have. So for that refusal the target may also give the HTTP client and the base URL that reach the block (`Target.HTTP`, `Target.URL`), and the kit writes the bodies itself: each call, with the field at the top of the request, in the event and deeper, in the binary form and in JSON under both names of its content type. Without them the case sends the binary form through the client, when the client speaks it, and writes a line `note` that says what it did not check. The repository runs the kit with them, through the handler in-process and through a UNIX socket.

## Released and planned

Released: the contract, the generated code, the handler, the loader and the kit. audit releases no program that serves the service: a Go process of yours does. Comes with the next release: many callers. Planned: `audit-receiver` ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)), its thin client, a tool of this repository that writes the table file from a Go table, the way a sidecar reaches the host of the pseudonym key, and clients for languages other than Go. The crate is a library; the service over the Rust emitter, for a program in Rust that runs the server inside its own process, is planned with the first program that needs it ([0052](../decisions/0052-audit-receiver-the-service-every-product-reports-to.md)).
