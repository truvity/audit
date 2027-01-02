# Connect a product

Send the first record from your own Go or Rust code. Your product uses the **emitter** library: it builds the record, checks it, and hands it to the queue.

You need a running writer ([Install](install.md)) and its configuration: your project, your scope and your actions. This page uses the project `example`, the scope `dev`, the component `billing` and the action `example.thing.create`.

## What to know first

- **An action has a row in your action table** and is listed in the `AuditCatalogue` document. The emitter refuses an action that has no row. The writer refuses an action that the catalogue does not list.
- **The sender name** is `<component>@<scope>`, here `billing@dev`. Your transport driver must send under this name, or the writer refuses every record. Get the name from `SenderName` (Go) or `sender_name` (Rust). Do not type it.
- **The product name** of your configuration must be the writer's project, and your scope its scope.
- **Programs in other languages** have no library. A Go process that you write can serve the [emitter service](../reference/emitter-block.md) on a socket beside them. A ready service is planned.

Choose a version on the [releases page](https://github.com/truvity/audit/releases) and use it for the library and the programs:

```sh
VERSION=<a version from the releases page, without the v>
```

## The message id

Make **one message id for one operation**, before the first send, and keep it with the operation. The writer stores each id once. It remembers ids for 14 days.

If a call gives no answer, you do not know whether the record arrived. **Send the same event again, with the same id and the same time.** If the first send arrived, the writer drops the repeat. A new id for the retry would store the fact twice.

The time matters. The id holds a time, and the emitter refuses an id that is more than two minutes away from the record's time. So set `OccurredAt` (`occurred_at` in Rust) together with the id. It may be up to 13 days old. A product that sends much later, from its own database table, reads [when a product may use an outbox](../reference/emitters.md#when-a-product-may-use-an-outbox).

## Required and best effort

| Call | Go | Rust | When it fails |
|---|---|---|---|
| Required | `EmitRequired`, or `EmitBlocking` | `emit_required`, or `emit_blocking` | The call returns an error, and **your operation fails**. Use it for anything that must be recorded, and for every use that is metered. |
| Best effort | `Emit` | `emit` | Your operation goes on. The emitter counts the lost record, and the next record of the same tenant says how many were lost. The count is lost if the process stops. |
| Wait, never fail | `EmitBlockingBestEffort` | `emit_blocking_best_effort` | As best effort, but the call first waits until the record is stored. |

An emit is answered only when the queue holds the message durably. Only a required call carries usage. A best-effort call with usage is refused.

## Go

```sh
go get "github.com/truvity/audit/emitter@v$VERSION"
go get atoom.id/transport/nats
```

The transport is the NATS driver of atoom ([atoom.id](https://atoom.id)), linked into your program. The program below sends one record, and sends it again with the same id.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"atoom.id/common/call"
	"atoom.id/socket"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	"atoom.id/transport/nats"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/truvity/audit/emitter"
)

func main() {
	ctx := context.Background()
	nc, err := natsgo.Connect(os.Getenv("NATS_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal(err)
	}
	svc, err := nats.New(nats.Options{
		JetStream: js,
		Stream:    "AUDIT",
		Subject:   "audit.example.events",
		Consumer:  "billing-emit", // the driver asks for a name; an emit reads nothing
		Emitter:   emitter.SenderName("billing", "dev"),
	})
	if err != nil {
		log.Fatal(err)
	}
	hc, stop := socket.InProcess(svc.Handler())
	defer stop()

	table, err := emitter.NewTable(
		[]emitter.Row{{
			Name: "example.thing.create", Component: "billing", Class: 6003,
			Activities: []emitter.Activity{{ID: 1}},
			Outcomes:   []emitter.Status{emitter.StatusSuccess, emitter.StatusFailure},
		}},
		map[string]string{
			"defs.schema.json":                 `{"$defs":{}}`,
			"example.thing.create.schema.json": `{"type":"object"}`,
		},
	)
	if err != nil {
		log.Fatal(err)
	}
	e, err := emitter.New(emitter.Config{
		Product: "example", Release: "1.0.0", Scope: "dev", Component: "billing", Table: table,
		Transport: transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...),
	})
	if err != nil {
		log.Fatal(err)
	}

	// Make the id once for the operation, and keep the time of the action with it.
	now := time.Now()
	ev := emitter.Event{
		Action:     emitter.Action{Name: "example.thing.create", ClassUID: 6003, ActivityID: 1},
		Status:     emitter.StatusSuccess,
		Caller:     "billing",
		Operation:  "CreateThing",
		MessageID:  emitter.NewUUIDv7(now),
		OccurredAt: now,
	}
	if err := e.EmitRequired(ctx, ev); err != nil {
		// No answer: send the same event again, with the same id and time.
		if err := e.EmitRequired(ctx, ev); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("sent", ev.MessageID)
}
```

`Caller` and `Operation` are required for an action of class 6003 (API activity): who called, and which operation. The class numbers are those of OCSF, the record format ([Record format](../reference/record-format.md)).

The table and its schemas are written by hand here. A real product generates them from one source ([Action table and catalogue](../reference/action-table-and-catalogue.md)).

**Check it.** Run it with `NATS_URL` set. Expected: `sent` and the id. Then [verify the log](../runbooks/verify-a-log.md): after one record it names two entries, the record and the seal entry. A second send of the same id adds no entry. If there is nothing, look at the writer's log for `an audit message was refused and quarantined` and [handle quarantine](../runbooks/handle-quarantine.md).

## Rust

```toml
[dependencies]
audit-emitter = { git = "https://github.com/truvity/audit", tag = "v<VERSION>" }
tokio = { version = "1", features = ["macros", "rt-multi-thread"] }
```

The Rust emitter talks to a transport driver on a UNIX socket, beside your product (`transport_socket`). Run atoom's transport driver for NATS there, with your sender name ([atoom.id](https://atoom.id)). To use your own client in place of the socket, see `Emitter::with_transport`.

```rust
use std::sync::Arc;
use std::time::SystemTime;

use audit_emitter::{Action, Activity, Config, DEFS_NAME, Emitter, Event, Row, Status, Table, new_uuid_v7};

const ROWS: &[Row] = &[Row {
    name: "example.thing.create",
    component: "billing",
    class: 6003,
    activities: &[Activity { id: 1, name: "" }],
    outcomes: &[1, 2],
    meters: &[],
}];
const SCHEMAS: &[(&str, &str)] = &[
    (DEFS_NAME, r#"{"$defs":{}}"#),
    ("example.thing.create.schema.json", r#"{"type":"object"}"#),
];

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let emitter = Emitter::new(Config {
        product: "example".into(),
        release: "1.0.0".into(),
        scope: "dev".into(),
        component: "billing".into(),
        table: Arc::new(Table::new(ROWS, SCHEMAS)?),
        transport_socket: "/run/example/audit/emit.sock".into(),
        pseudonyms: None,
        correlation: None,
        now: None,
    })?;

    // Make the id once for the operation, and keep the time of the action with it.
    let now = SystemTime::now();
    let millis = i64::try_from(now.duration_since(SystemTime::UNIX_EPOCH)?.as_millis())?;
    let event = Event {
        action: Action {
            name: "example.thing.create".into(),
            class_uid: 6003,
            activity_id: 1,
            activity_name: String::new(),
        },
        status: Status::Success,
        caller: "billing".into(),
        operation: "CreateThing".into(),
        message_id: Some(new_uuid_v7(millis)),
        occurred_at: Some(now),
        ..Event::default()
    };
    if emitter.emit_required(event.clone()).await.is_err() {
        // No answer: send the same event again, with the same id and time.
        emitter.emit_required(event).await?;
    }
    Ok(())
}
```

## People, tenants and usage

- **Tenant** is the customer an event belongs to (`Tenant`). The seal host encrypts the details under that customer's keys.
- **A person** is named by a pseudonym, never by their identifier. Set `Subject` and give the emitter `Pseudonyms`, which asks the seal host for the pseudonym ([Emitters](../reference/emitters.md#a-ready-pseudonym)).
- **Usage** is the part of an event that counts something, such as requests. It needs a meter in the row and a `usage` log in the `AuditLog` ([Usage event](../reference/usage-event.md)).

A record that the emitter refuses returns an error with a reason and a path, and never the value.

## Test your messages in CI

The emitter cannot know what the writer knows. So test in your own CI, with your own driver, that the writer would accept your messages: `audit-writer try` judges them by the writer's rules and stores nothing. See [a record, accepted and refused](../examples/a-record.md), and [the input that `try` takes](../../writer/README.md#the-input).

## What was tested

The Go program was run against the 0.36.0 writer, seal host and a NATS server, with local stand-ins for the storage. Its record was stored once, also with the second send. The Rust program was type-checked against the library and was not run, and the transport driver beside a Rust program was not run.
