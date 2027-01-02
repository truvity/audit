# emitter

The audit emitter: the library inside each emitting process ([0002](../docs/decisions/0002-pieces-and-holders.md)). From one call it builds one message, an OCSF security record as RFC 8785 canonical JSON ([0004](../docs/decisions/0004-the-record-format.md)), checks it against the product's action table, and hands it to atoom's [transport port](https://github.com/truvity/atoom/blob/master/transport/docs/transport-port.md) as a `Message` whose id is the record's `metadata.uid` and whose payload is the record ([the message](../docs/reference/emitters.md#the-message)). What one call does, the three calls and what the emitter refuses are on the [emitters page](../docs/reference/emitters.md).

**Planned** ([0052](../docs/decisions/0052-audit-receiver-the-service-every-product-reports-to.md)): the library becomes the inside of `audit-receiver`, the service that every product reports to through a thin client. A program that calls the library today may do so until it moves.

| Language | Name | State |
|---|---|---|
| Rust | the crate `audit-emitter` (`audit_emitter`) in this directory | Built. Moved from sluis's `sluis-audit`, with the same bytes. |
| Go | the module `github.com/truvity/audit/emitter`, package `emitter`, in this directory | Built. Moved from sluis's `kits/go/audit`, with the same bytes. |

The usage part ([0006](../docs/decisions/0006-the-usage-class.md), [0007](../docs/decisions/0007-meters.md), [0017](../docs/decisions/0017-the-organisation-of-a-usage-record-is-optional.md)) is built in both: the same call builds the record's [usage events](../docs/reference/usage-event.md) under its message id, and the message carries both in the [envelope](../docs/reference/emitters.md#the-message).

## Use it from Rust

The crate is consumed from git, by tag, like atoom's crates. Releases follow [releasing](../docs/release.md) ([0016](../docs/decisions/0016-distribution-and-the-lambda-shape.md)); pin the latest tag.

```toml
[dependencies]
audit-emitter = { git = "https://github.com/truvity/audit", tag = "vX.Y.Z" }
```

```rust
use std::sync::Arc;
use audit_emitter::{Action, Config, Emitter, Event, Pseudonyms, Status, Table};

let emitter = Emitter::new(Config {
    product: "example".into(),      // metadata.product.name and unmapped.example
    release: "1.4.0".into(),        // metadata.product.version
    scope: "prod".into(),           // metadata.log_name
    component: "billing".into(),    // actor.user.uid is billing@prod
    table: Arc::new(Table::new(ROWS, SCHEMAS)?), // the product's generated action table
    transport_socket: "/run/example/audit/emit.sock".into(),
    pseudonyms: Some(Pseudonyms { mac: Arc::new(host_mac), label: "example-pseudonym-v1".into() }),
    correlation: None,              // atoom_socket::call::correlation
    now: None,                      // the system clock
})?;
emitter.emit(Event { action, status: Status::Success, ..Event::default() }).await?;
```

## Use it from Go

The module is tagged `emitter/vX.Y.Z`, with the one version of the repository; the first Go tag was v0.17.0 ([0016](../docs/decisions/0016-distribution-and-the-lambda-shape.md)), and releases follow [releasing](../docs/release.md), as for Rust.

```go
import (
	"atoom.id/common/call"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	"github.com/truvity/audit/emitter"
)

table, err := emitter.NewTable(rows, schemas) // the product's generated action table
e, err := emitter.New(emitter.Config{
	Product:    "example",
	Release:    "1.4.0",
	Scope:      "prod",
	Component:  "billing",
	Table:      table,
	Transport:  transportv1alpha1connect.NewTransportServiceClient(hc, url, call.ClientOptions()...),
	Pseudonyms: &emitter.Pseudonyms{Mac: hostMac, Label: "example-pseudonym-v1"},
})
err = e.Emit(ctx, emitter.Event{Action: action, Status: emitter.StatusSuccess})
```

`emitter.BuildRecord` is the pure serialiser behind the emitter, for a product's generator of example records: it takes a `RecordInput` and depends on no clock and no `Mac`.

## Use it from a process that is not in Go

The same emitter is a Connect service, `audit.emitter.v1alpha1.EmitterService`, for a Go process that serves it on a UNIX socket beside a product in another language ([0040](../docs/decisions/0040-the-emitter-is-a-block.md)). The contract is [`proto/audit/emitter/v1alpha1/emitter.proto`](proto/audit/emitter/v1alpha1/emitter.proto), the generated Go code is in `gen/`, the handler is the package `emitterblock`, which also loads an action table from a file (`LoadTable`), and the kit is the package `conformance`. The page is [emitter block](../docs/reference/emitter-block.md). The process that serves it today is not in this repository. Planned: `audit-receiver`, built here, serves the same contract over TLS ([0052](../docs/decisions/0052-audit-receiver-the-service-every-product-reports-to.md)). The Rust crate is a library today; the service over the Rust emitter, for a program in Rust that runs the server inside its own process, is planned with the first program that needs it.

## Usage

A metered action's row names its meters, and its event carries the usage part. Only the required call carries one (`EmitRequired` or `EmitBlocking`, Rust `emit_required` or `emit_blocking`): the operation fails when the transport does not hold the message durably, and a best-effort call with a usage part is refused.

```go
row := emitter.Row{Name: "example.read", /* class, activities, outcomes */ Meters: []emitter.Meter{
	{Name: "example.requests", Unit: "requests", Kind: emitter.MeterCount}, // records success
}}
err = e.EmitRequired(ctx, emitter.Event{
	Action: action, Status: emitter.StatusSuccess, Tenant: "acme",
	Usage: &emitter.Usage{
		CustomerID: "cust-42", ProductID: "example", // required
		OrganizationID: nil,                         // optional: nil when the product does not know it, never ""
		Uses: []emitter.Use{{Meter: "example.requests", Amount: 1}},
	},
})
```

```rust
emitter.emit_required(Event {
    action,
    status: Status::Success,
    tenant: "acme".into(),
    usage: Some(Usage {
        customer_id: "cust-42".into(),
        product_id: "example".into(),
        organization_id: None, // optional: None when the product does not know it, never Some("")
        uses: vec![Use { meter: "example.requests".into(), amount: 1 }],
        ..Usage::default()
    }),
    ..Event::default()
}).await?;
```

| Part | What it is |
|---|---|
| `Meter` in a `Row` | A meter the action may carry: name (the event `type`), unit, kind (`count` or `gauge`), the combination of a gauge (`avg`, `max`, `last`), the outcomes it records (success when none is listed) and whether it is retired. `NewTable` / `Table::new` refuse a meter no `Meter` document could declare, and one name declared two ways. |
| `Usage` | `customer_id` and `product_id` (required), `organization_id` (optional), `request_id`, the aggregation key (the tenant when empty) and the uses. |
| `Use` | A meter of the row and a signed amount within plus or minus (2^53 - 1). One usage event each, for an outcome the meter records. |
| `BuildUsage` / `build_usage` | The pure builder of the events, for the vectors and a product's examples |
| `EncodePayload`, `SplitPayload` / `encode_payload`, `split_payload` | The payload of a message: the bare record, or the envelope of the record and its events |
| `Message` / `message` | The payload an event makes, without sending it |

### A use stored as a plain row

A product whose effect cannot be undone writes a plain row in the transaction of the action (a new UUIDv7, the time, the customer, the meter and the amount), and needs no emitter there. Its relay later makes one call from the row alone, with the row's id and time, and deletes the row when the call succeeds ([an event that says when it occurred](../docs/reference/emitters.md#an-event-that-says-when-it-occurred)).

```go
err = e.EmitRequired(ctx, emitter.Event{
	Action: action, Status: emitter.StatusSuccess, Tenant: row.Tenant,
	MessageID: row.ID, OccurredAt: time.UnixMilli(row.OccurredAtMS), // the time of the action, at most 13 days back
	Usage: &emitter.Usage{CustomerID: row.Customer, ProductID: "example", Uses: []emitter.Use{{Meter: row.Meter, Amount: row.Amount}}},
})
```

```rust
emitter.emit_required(Event {
    action,
    status: Status::Success,
    tenant: row.tenant,
    message_id: Some(row.id),
    occurred_at: Some(UNIX_EPOCH + Duration::from_millis(row.occurred_at_ms)),
    usage: Some(Usage {
        customer_id: row.customer,
        product_id: "example".into(),
        uses: vec![Use { meter: row.meter, amount: row.amount }],
        ..Usage::default()
    }),
    ..Event::default()
}).await?;
```

Adding the usage part adds the field `meters` to the Rust `Row` and `usage` to the Rust `Event`: a struct literal of either names it (`meters: &[]`, `..Event::default()`).

## What a product configures

The emitter speaks audit's neutral model ([0003](../docs/decisions/0003-the-neutral-model.md)). A product maps its own words to it, in its own repository.

| `Config` | What it is | In the record |
|---|---|---|
| `product` | The product's name | `metadata.product.name`; the product object `unmapped.<product>` |
| `release` | The product's release | `metadata.product.version` |
| `scope` | The scope of the log | `metadata.log_name`; the second half of `actor.user.uid` |
| `component` | The emitting component | `actor.user.uid` as `<component>@<scope>`; `application.name` and `service.name` where the class requires them |
| `table` | The product's action table and its generated schemas | Every record is held to the schema of its row |
| `transport_socket` (Rust), `Transport` (Go) | The emit socket of the transport port (Rust), or the client of the port (Go) | In Rust, `Emitter::with_transport` gives another client transport, such as a product's own client that carries its call context |
| `pseudonyms` | The `Mac` of the `pseudonym` purpose and the domain label | `user.uid` or `resources[].uid`, as `p1.<YYYYMM>.<value>` ([0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md)). A subject with a [ready pseudonym](../docs/reference/emitters.md#a-ready-pseudonym) needs none |
| `correlation` | Where the correlation id of the call being served is read; by default atoom's call context | `metadata.correlation_uid`, unless the event names its own (`CorrelationID`, `correlation_id`) |

- **The sender name** that the transport driver must be told is `<component>@<scope>`: `SenderName(component, scope)` or `e.SenderName()` in Go, `sender_name(component, scope)` or `emitter.sender_name()` in Rust. A host passes it to its driver and never writes the name by hand: the writer refuses every other name.
- **The emitter refuses what no writer can accept**: at start a `release` that is not a semantic version (`0.0.0-dev` is one), a `product` or a `scope` of a form no project or log can have, and a sender name above 255 bytes; in the table an action name no catalogue can hold; at the call a tenant that is not a tenant id. The forms are on the [emitters page](../docs/reference/emitters.md#what-it-refuses).
- **The `Mac`** is a trait: the emitter holds no key and no client of a key service. A product implements it over the host of atoom's `seal` block that serves it; until that block exists, over its own key service ([0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md), "Planned work in atoom").
- **The label has no default.** It is the product's ([0018](../docs/decisions/0018-the-pseudonym-domain-label-is-the-products.md)): a label is part of every pseudonym, so each product names its own, and sluis keeps `sluis-pseudonym-v1`.
- **A summary that stands for several facts** says so in `Event.Facts` (Go): when it is lost, the total of lost facts counts them all ([0005](../docs/decisions/0005-the-security-class.md)). The Rust crate has no such field yet, as sluis's had none.
- **The message id is the caller's when it gives one** (`Event.MessageID` in Go, `Event.message_id` in Rust): a UUIDv7 in the canonical lower-case form, made when the message is built: at the time of the call, or, for an outbox, at the action that the message records and never at an earlier reservation or attempt (that earlier id may travel in the event as `data.request_id`). A product that retries an operation passes the id of the first attempt, so the writer stores the message once. After a call that ends without an answer, [what the product does](../docs/reference/emitters.md#when-a-call-ends-without-an-answer) ([0034](../docs/decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md); when the id is made, [0035](../docs/decisions/0035-the-message-id-is-made-when-the-message-is-built.md)). The emitter refuses any other id with `failed_precondition`, reason `message_id`. Without one, it makes a fresh UUIDv7 for each call, as before. `NewUUIDv7`, `ParseUUIDv7` and `CheckMessageID` (Go) and `new_uuid_v7`, `parse_uuid_v7` and `check_message_id` (Rust) are exported for the product that makes the id first. The Rust `Event` gained a field, so a literal needs `..Event::default()`.
- **An event may say when its action occurred** (`Event.OccurredAt` in Go, `Event.occurred_at` in Rust; [0046](../docs/decisions/0046-an-event-may-say-when-it-occurred.md)): only with a message id of the caller, made at the action too. It is the record's time and the time of its usage events, and it may be 13 days behind the emitter's clock and two minutes ahead. The emitter refuses anything else with `failed_precondition`, reason `occurred_at`, or `message_id` for an id that is far from the time. The Rust `Event` gained a field, so a literal needs `..Event::default()`.
- **A message built earlier is sent as it is** (`SendMessage` in Go, `send_message` in Rust). The outbox of a product whose effect cannot be undone makes the id and builds the message at the time of the action, and stores the id and the payload bytes that `Message` (`message` in Rust) returned, and its relay sends them later, minutes or hours on, with the same id. The call is blocking, counts nothing as lost, and checks the frame (a UUIDv7 id, a record or an envelope, the schema of the record's action, `metadata.uid` equal to the id, the id's time within two minutes of the record's) and the age of the id. The writer takes such a message as late, until its stale window of 14 days ([0034](../docs/decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)).
- **A message more than 13 days old is not sent** ([0050](../docs/decisions/0050-when-a-product-may-use-an-outbox.md)): `SendMessage` and `send_message` refuse it with `failed_precondition`, reason `too_old`, path `message_id.time`, whatever the clock said when it was built. The product keeps the row.
- **An event may name its release and carry a caller's count of lost facts** (`Event.Release` and `Event.CallerLost` in Go, `Event::release` and `Event::caller_lost` in Rust, record 0052): [emitters](../docs/reference/emitters.md#the-release-of-an-event-and-a-callers-count-of-lost-facts).
- **A repair names the row it stands for** (`Event.OriginalID` in Go, `Event.original_id` in Rust): a canonical UUIDv7 older than the new message id. The emitter writes it as `original_id` of the product object and as `data.original_id` of each usage event, and refuses any other value with the reason `original_id`. A product object may not have a member of that name. `CheckOriginalID` (Go) is exported. Upgrade the writer first. The Rust `Event` gained a field, so a literal needs `..Event::default()`; a literal of `UsageInput` names the new `original_id`.
- **A caller that a gate or a seal host verified is the actor** (`Event.VerifiedCaller` in Go, `Event.verified_caller` in Rust; [0038](../docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)). The value is the canonical workload name, `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>`, and the record then has `actor.user.uid` as that name, in clear and never a pseudonym, and `actor.user.type_id` 4 ("workload or client", an extension beyond OCSF 1.9.0's user types 0, 1, 2, 3 and 99). Empty, the actor is the emitting component with type 3, as before. The emitter verifies nothing; the component that sets it has. A name that is not canonical (a pseudonym, an e-mail address, a component name, a wildcard, another shape, above 256 bytes) is refused with the reason `schema` and the path `actor.user.uid`. `CanonicalWorkloadName` and `UserTypeWorkload` (Go), `is_canonical_workload_name` and `USER_TYPE_WORKLOAD` (Rust) are exported. The issuer that verified the caller goes in the product object, as an optional member that the product's table declares (`issuer`, of the type `ident`, in the examples). A workload or a client that a record concerns is still a `Subject` and a pseudonym. The Rust `Event` gained a field, so a literal needs `..Event::default()`.
- **A receiving gate's refusal of a caller it could not verify names no verified caller** (`Event.UnverifiedCaller` in Go, `Event.unverified_caller` in Rust; [0039](../docs/decisions/0039-the-receiving-gate-records-the-verified-caller.md), [0042](../docs/decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md)). A token that did not verify has no canonical name, so the record then has `actor.user.uid` `unknown` and `actor.user.type_id` 0 (Unknown), as [0004](../docs/decisions/0004-the-record-format.md#the-attributes-a-class-requires) says for a record that established no subject; the closed reason goes in `StatusCode`. It is taken only on class 6003 API Activity with the status Failure, and never beside `VerifiedCaller`; any other use is refused with the reason `schema` and the path `actor.user.uid`. A refusal that comes after the caller verified names it in `VerifiedCaller`, type 4, which the writer takes on a failure too. The emitter never sets it; left false, the actor is the component or the verified caller, as before. The writer takes this actor only from an emitter on its `--workload-emitters` list ([record format](../docs/reference/record-format.md#a-verified-workload-caller)). The Rust `Event` gained a field, so a literal needs `..Event::default()`.
- **The table has no default.** A product's table, its generator and the vectors of its own actions stay in the product's repository ([action table and catalogue](../docs/reference/action-table-and-catalogue.md)).

## The vectors

`vectors/` holds the shared vectors that the Rust crate and the Go package both pass, so that both write the same bytes ([0016](../docs/decisions/0016-distribution-and-the-lambda-shape.md)):

| File | What it fixes |
|---|---|
| `pseudonym-vectors.json` | From a scope, tenant, kind, identifier and a test key to a [ready pseudonym](../docs/reference/emitters.md#a-ready-pseudonym), and which forms and months are taken. |
| `record-vectors.json` | Records built from resolved inputs, with their SHA-384; pseudonyms, ids, the inputs of the `Mac`, refusals, the e-mail shape and the canonical workload names. The product of every case is `example`. |
| `jcs-vectors.json`, `jcs-corpus/` | RFC 8785: the vectors of the record profile, and the corpus of the RFC's author with its licence |
| `jcs-differential.tsv` | The canonical text, or `!refused`, that both languages produce for the corpus and the records. A changed byte is a changed record hash and needs a decision, not a regeneration. |
| `schema-policy-vectors.json` | The policy of the schema documents of a catalogue ([0004](../docs/decisions/0004-the-record-format.md)) |
| `semver-vectors.json` | The releases a record may name |
| `name-vectors.json` | The forms of a product, a scope, an action name and a tenant, and the bound of the sender name. The tests of `config/` and `writer/` read it too, so that the emitter's forms stay theirs. |
| `usage-vectors.json` | Usage events built from resolved inputs, with and without an organisation, several in one message and the outcomes a meter records; the refusals of a usage part; the payloads of the envelope and the payloads a reader refuses. The meters are the example meters `example.*`. |
| `usage-names.json` | The names of a usage event: values that the forms of a meter, a unit, a product and a customer accept and refuse ([0049](../docs/decisions/0049-the-names-in-a-usage-event-have-one-form.md)). The writer and the configuration loader read it too, and another program may copy it. |
| `message-id-vectors.json` | The message id a caller supplies ([0034](../docs/decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)): the canonical UUIDv7 form, and the 120000 ms the time of the id may be from the time of the record. |
| `occurred-at-vectors.json` | An event that says when it occurred ([0046](../docs/decisions/0046-an-event-may-say-when-it-occurred.md)): the edges of the time and of the id's distance from it, the refusals, and the bytes of one stored row built late. The emitter block is held to it too. |
| `caller-lost-vectors.json` | A caller's count of lost facts (record 0052): good and bad values, and the record of a row that carries it and a release of its own |
| `correlation-id-vectors.json` | The correlation id that an event names: good and bad values, and the record of an event whose id wins over the call's |
| `refusal-kind-vectors.json` | The kind of each refusal for a product with stored rows (record 0052), one line or more for each reason |
| `original-id-vectors.json` | The `original_id` of a repair ([0050](../docs/decisions/0050-when-a-product-may-use-an-outbox.md)): good and bad values against one message id, and the bytes of the record and the usage events of one repair. Go and Rust pass it. |
| `merkle-vectors.json`, `merkle-vectors.py` | RFC 6962 trees: the roots of every size and every inclusion and consistency proof of a tree of thirteen leaves, made by the Python program beside it, which shares no code with the product. The writer's tests read it ([writer/](../writer/README.md)); sluis's Rust indexer reads its copy until the indexer moves here. Moved from sluis's `kits/conformance/audit` with the writer. |

## Run the tests

```sh
devbox run -- just build test    # both languages
devbox run -- just lint          # golangci-lint, rustfmt and clippy
```

The Go test `TestDifferentialWithRust` rewrites `vectors/jcs-differential.tsv` with `AUDIT_UPDATE_GOLDEN=1`; the Rust test reads the same file.
