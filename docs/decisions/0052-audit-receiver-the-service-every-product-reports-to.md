# 0052. `audit-receiver`: the service that every product reports to

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Nothing of it is built. It partly supersedes [0040](0040-the-emitter-is-a-block.md), [0002](0002-pieces-and-holders.md), [0011](0011-evidence-encryption-and-pseudonyms.md), [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md), [0046](0046-an-event-may-say-when-it-occurred.md) and [0050](0050-when-a-product-may-use-an-outbox.md) ([which words](#which-words-it-overtakes)). Partly superseded by [0055](0055-a-short-cut-of-the-queue-is-up-to-half-the-callers-limit.md): a cut of the queue of up to half the caller's time limit fails no call.

## Context

- **A product that links the emitter is rebuilt for our changes.** A new queue, a new driver or a repair of the emitter reaches a product only with a new build and a new release of that product.
- **A product in another language cannot link the emitter at all.** [0040](0040-the-emitter-is-a-block.md) made the emitter a service, for a helper on a UNIX socket that another repository was to build. A helper in each pod puts the queue's password in every product pod, restarts the product for each new version of our part, and takes its component name from hand-written configuration.
- **One way for all is simpler than two.** A product in Go and a product in Kotlin then keep the same rules, and the emitter's logic is written once.
- **Two things allow a service outside the pod now.** A product may store first and report later ([0046](0046-an-event-may-say-when-it-occurred.md), [0050](0050-when-a-product-may-use-an-outbox.md)). atoom has a TLS listener that checks the caller, and `audit-seal` uses it ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md), [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)).

## Decision

### The service

- **One `audit-receiver` for each project (product), two copies, installed beside that project's writer.** It lives in this repository.
- **It serves the existing `audit.emitter.v1alpha1.EmitterService`,** all six calls, over TLS only, with a verified workload token on every call, as `audit-seal` does. Its audience is its own: `audit-receiver.<project>`.
- **It is the normal way for every product, in any language.** The product holds a thin client ([below](#what-the-product-holds)). Today's Go library becomes the inside of the receiver.
- **Every program reports through the same contract, without exception.** What may differ is where the server is ([below](#where-the-server-is)).
- **A program that calls the library directly today may do so until it moves.** The same holds for a product that reports through a helper in its pod. Its records do not change with the move. When the last one has moved, the library is only the inside of the server.
- **The receiver and a quota service never call each other.** The product asks quota before the work and reports to the receiver after it.
- **It stores nothing.** It answers when the emitter's call returns: for a call that waits, when the queue holds the message.
- **It keeps trying to reach the queue for ever,** also after its login to the queue has ended and been renewed. A cut that is shorter than the caller's time limit fails no call.
- **The queue's credentials are in the receiver only.** No pod of a product that uses it holds them.
- **One copy always answers.** The two copies run on different nodes. An update starts a new copy and waits until it is ready before it stops an old one, and a drained node never takes the last one. A copy that stops first leaves the service's addresses while it still answers, then finishes the calls it has. The time for that is longer than the longest call. The program does its part of this; the placement and the disruption budget are the installation's chart.
- **It has a service account of its own,** not shared with the writer. It may publish to the project's stream and not read or manage it. The writer may read and not publish.

### Where the server is

A program holds a client of the contract: the generated one alone, or a thin wrapper around it. It does not know which of these servers answers, except by its settings.

| Server | For whom | State |
|---|---|---|
| **`audit-receiver`,** over the network | Every product. The normal way | Planned |
| **The same server inside the program's own process,** over a connection in memory | A program that the receiver needs for its own work, such as the host of the keys, because the two would wait for each other. An installation with no place for a service that runs all the time, such as a function or a single host | Planned with the first program that needs it. In Go the handler exists ([0040](0040-the-emitter-is-a-block.md)). In Rust the emitter exists, and the handler over it is new work. This is a lasting, supported shape, and no step on the way to the receiver. The program may hand the server any transport of its own, for example one that writes to standard output during local development. Such a transport holds nothing durably, so it is for development only. |
| **A server in memory that writes each event to the program's own log output** | A program that has no audit log at all and wants the same calls | Possible, not planned. Such a program may also log directly |

- **With the server inside, a program is still rebuilt for our changes,** and it holds the login of the queue, or writes to a spool. It gains the one contract, and may move to the receiver later by a setting.
- **The server that only logs is no audit.** Nothing is sealed, signed or proved. It says so at its start. A program that has a writer never uses it, and no server falls back to it when the queue is down.
- **Nobody signs in to a server in the same process.** There is one caller, the program itself. Product, scope and component are its settings.

### What may change behind it

The product must not notice any of this. The contract names no queue, and its answer means one thing: **the message is held durably.**

- **The queue and its driver are the receiver's configuration,** through atoom's transport port. To change them is a rollout of the receiver and the writer, and no build of a product.
- **Receiver and writer without a queue: kept possible, not built here.** It is the direct mode of [0002](0002-pieces-and-holders.md#the-transport). The answer then comes only when the writer, or a spool on a disk, holds the message. A batch of the writer stays open for up to 5 seconds, so a call without a spool can wait that long. That suits a stored row and not a sign-in.
- **Gathering many messages into one send to the queue: kept possible, not built here.** Three limits hold for it. Each message keeps its own id and its own answer. The receiver answers a caller only after the queue holds that caller's message. It never adds up the uses of two ids, because the writer could then not drop a repeat and a bill could not be checked line by line.
- **A product that wants fewer messages adds up before it makes the id:** one row, one id, one amount.

### Who calls

- **A reviewed list gives each workload (service account) one component.** No wildcard, no default component, and no role for a `default` service account. A caller that is not listed is refused (`permission_denied`, reason `caller`).
- **Two workloads may have the same component,** for example while an account is renamed. One workload never has two.
- **The receiver holds one emitter for each component,** and each names itself to the queue by its [sender name](../reference/emitters.md#the-sender-name). Product and scope are the receiver's configuration.
- **An action whose table row names another component is refused.**
- **`SendMessage` is held to the same list.** The receiver reads the stored message and refuses one whose component, product or scope is not the caller's (`permission_denied`, reason `rule`). The component of the usage events is checked too.

### What the product holds

A client generated from the proto, without atoom and without the emitter. The rules are the same in Go and in Kotlin. The time values are proposals, to be checked by the measurement in a cluster.

- **Who it is:** a projected workload token on every call (`Authorization: Bearer`), with the audience `audit-receiver.<project>` and a life of 10 minutes. The receiver accepts no longer life unless it is set to, and never more than an hour. The client reads the file again for each call, or at least once a minute. It checks the server's certificate against the installation's CA, and shows none itself. A token for the receiver is refused by every other service, so a product that calls two services has two tokens.
- **What it does not say:** its component, product and scope. The receiver knows them from the token and its own configuration.
- **The id is made once,** a UUIDv7, when the action happens. It is stored before the first send, and every repeat sends the same id, the same `occurred_at` and the same content.
- **The message id is not quota's id.** A product that asks a quota service first has two ids, each made by its own rule, and never sends one for both. It may put quota's id into `request_id` of the usage, so that the two can be compared later.
- **The time limits are defaults,** and a product may set its own: 5 seconds for a stored row, 2 seconds for a required call, half a second for a best-effort call.

| Answer | What the client does |
|---|---|
| Success | The row is sent |
| No answer: a broken connection, or `unavailable`, `deadline_exceeded`, `canceled` or `unknown` without a reason | It does not know. The same row again after 1 second, then twice as long each time up to 5 minutes, with a random part. No answer for more than 5 minutes is an alert |
| `unauthenticated` | It reads the token again and repeats once. Refused again, all rows wait |
| Any other error without a reason, such as `unimplemented` from a wrong address | All rows wait, with an alert at once |
| A refusal with a reason | By the reason: [the row is wrong, this row waits, or all rows wait](#is-the-row-wrong-or-the-service) |

- **Each try has a limit of its own, and a repeat goes out on a new connection.** One kept connection stays on one copy, and that copy may be dead. The client also pings a kept connection.
- **Some faults of the installation look like no answer,** such as a wrong CA, a missing token file, or a wrong address that answers with a web page. The alert after 5 minutes finds them.
- **An action that must not happen without its record uses `EmitBlocking`.**
- **A required call** always carries an id, which the client makes if the product has none. It has one try of 1 second and at most one repeat, inside its 2 seconds. Without success the action does not happen. A record of an action that then did not happen is possible after a lost answer, as it is today.
- **An unsent row raises the alerts of [0050](0050-when-a-product-may-use-an-outbox.md#what-the-relay-does)** after one hour and after 10 days, and is refused after 13 days.

### Repeats

- **Every call that carries usage must carry the product's `message_id`.** Without it the call is refused (`failed_precondition`, reason `message_id`). The product makes the id at the action ([0035](0035-the-message-id-is-made-when-the-message-is-built.md)). Otherwise a repeat after a lost answer is a second message, and the use is billed twice.
- **A repeat sends the same id and `occurred_at`** ([0046](0046-an-event-may-say-when-it-occurred.md)). The writer stores an id once.
- **An event without usage may come without an id,** as in the library. A repeat then makes a second record of one fact, and bills nothing ([choice 2](#the-maintainers-choices)).

### Store first, report after

- **The product should store a plain row in the transaction of its action, and report it later** with one `EmitBlocking` ([0046](0046-an-event-may-say-when-it-occurred.md), [0050](0050-when-a-product-may-use-an-outbox.md)).
- **What [0050](0050-when-a-product-may-use-an-outbox.md) keeps out of an outbox keeps the required call:** a grant, an issued credential, a token signature, a PIN release, a read of the log, and an action that writes nothing in the product's database. They fail while the receiver is down.
- **A row that is wrong is not retried automatically.** It is kept, marked and alerted. What a person does next depends on the cause:
  - **The cause was outside the row,** such as an older receiver or a wrong clock: the row goes back unchanged, with the same id.
  - **The content itself must change:** never under the same id. An earlier try may be stored although its answer was lost, and the writer then drops the corrected one without a word. The correction is a repair as in [0050](0050-when-a-product-may-use-an-outbox.md#how-a-person-repairs-a-row): a new id, today's time, and the old id in `original_id`. A use still counts once, because a reader does not add a repair whose `original_id` is in the log. A gauge sample is written off.

### Is the row wrong, or the service?

A receiver or a helper that was rolled back refuses good rows, because it does not know a newer field or action. So does one with a wrong list of callers. Those rows must not be marked as refused. The reason decides, for the receiver, for a helper in the pod and for the library:

| Kind | Reasons | What the product does |
|---|---|---|
| **The row is wrong** | `bound`, `envelope`, `message_id`, `too_old`, `original_id`, `occurred_at` with the path `occurred_at.past`, and `schema` with any path but `action` and `release` | Marks the row, raises an alert, goes on with the others |
| **This row waits** | `unknown_field`, `meter`, `schema` with the path `action` (an action that is not in the table) or `release`, `occurred_at` with the path `occurred_at.future`, `keys` with `failed_precondition`, `call`, `rule` | Keeps the row unsent, raises an alert at once, goes on with the others, tries this one again every hour |
| **All rows wait** | `token`, `caller`, `keys` with `unavailable` | Stops sending, raises an alert at once, tries one row again every 5 minutes |
| **No answer** | `upstream` (the queue or the key host failed), `deadline`, `canceled`, `internal`, and `schema` with the code `internal` | As for a broken connection: the same row again, soon |

- **A reason that the product does not know means: this row waits.** Waiting loses nothing, and a wrong mark needs a person for every row.
- **The 13 days still run.** A row that waits too long becomes `too_old`, is marked, and a person repairs it ([0050](0050-when-a-product-may-use-an-outbox.md)). The alert comes at the first refusal, not at that age.
- **One case cannot be told apart:** an older table whose schema lacks a new member refuses with `schema`, like a wrong row. The order of a rollout prevents it. If it happens, a person puts the marked rows back with the same ids.
- **A required call has no row.** Any refusal fails its action. The kind only tells people where to look.
- **The list is part of the contract:** a table in the reference page and a file of test values beside it, one line for each reason. A new reason is not added without its kind.

### The list of actions

- **The receiver loads the [table file](../reference/emitter-block.md#the-action-table-as-a-file) of 0040 at its start.** The project's `AuditCatalogue` is not enough today: it holds action names, schemas and meter names, and not the component, class, activities or outcomes. Its `table` is planned ([0023](0023-the-fields-of-the-configuration-kinds.md)).
- **A tool of this repository writes the table file from a Go table,** so that a product keeps one source.
- **`caller_lost` needs no change of a product's schemas.** Like `original_id`, it is checked and set aside before the record is held to the schema. `lost` is different: the schema allows it.
- **It also reads that catalogue, from the writer's source,** and is ready only when every action of its table is there with the same schema and meters.
- **There is no reload.** A new table is a rolling restart of the receiver.
- **Order of a rollout:** the writer's catalogue, then all receiver copies, then the product.
- **An old action or meter stays** until no old pod and no unsent row exists. A newer table must still accept a message that an older copy built.
- **It shows its version, its product and scope, the table's digest and its list of actions** on its health port and in a start line.

### The product's release

This is the hardest part. Today the release is fixed when the emitter starts (`Config.Release`), and no request carries one.

- **Proto:** a new field `release` of `Event`. `SendMessage` needs none: the stored message holds its release.
- **Library (Go):** `Event.Release`, checked as `Config.Release` is. Empty, the configured one is used. A host may configure none, and then every event must carry one.
- **Handler:** maps the field. The receiver configures no release.
- **A client that sends none** is refused by the receiver (`invalid_argument`, reason `schema`, path `release`). It gets no guessed release.
- **A receiver older than the field** refuses it as `unknown_field`. Receivers are upgraded first.
- **It is the release that acted.** The product stores it in the row with the action and sends the stored value, also after an update between two tries. Then every try of one id has the same content.
- **The release is the product's word.** audit cannot check it.

### Facts lost while the receiver cannot be reached

- **The product counts them,** for each tenant, as [0005](0005-the-security-class.md) says for an emitter. `caller_lost` counts every best-effort fact that the caller lost before a call or without an answer. What the receiver answered is still the receiver's to count.
- **The receiver counts its own losses for each component and tenant,** and each copy for itself. A product without tenants therefore sees one total for the whole component.
- **It reports the total in a new field,** `caller_lost` of `Event`: process, total and since. The record holds it as a member of that name beside `lost`. The writer takes it before a receiver sends it. `BuildMessage` refuses it.
- **A count in the log covers only what reached the receiver.** A product that restarts loses its total, and a product that never gets through reports nothing. A timeout may be counted on both sides.

### A person's identifier

This changes what 0011 promises ([choice 1](#the-maintainers-choices)).

- **The raw subject, which may be a name or an address, travels from the product to the receiver,** inside one installation, and is replaced by the pseudonym there.
- **TLS ends in the receiver.** The installation puts no proxy or mesh that ends it before. audit cannot check this.
- **It stays in memory.** It is never on disk, in a log, an error, a metric or a trace. The receiver protects its memory as `audit-seal` does (no swap, no core file), or does not start.
- **The receiver is a caller of the seal host with the role `emitter`,** for `Mac` under `pseudonym` and nothing else.

## Measured cost

- One shared machine, loopback, 2027-01-01, against the library in the product's process: with reused connections about **+0.5 ms at p50 and +0.8 to +1.0 ms at p99** (1 and 8 callers).
- A new connection for each call adds 2 to 4 ms at p50, more at 64 callers. The token check is about 0.08 ms, on every request.
- Not measured: a real network (by arithmetic, one more round trip on a warm connection), pods and CPU limits, the queue with TLS or replicas, the pseudonym call, overload. Measure in a cluster before the first use.

## Tests that must exist before the first use

- The queue's driver is exchanged for another while a product keeps running, and the product is not built or restarted.
- A Go client and a Kotlin client pass the same cases of the table above.
- A message built by copy 1 is sent by copy 2, which runs the next version with the next table.
- Both copies down: required calls fail, rows wait and then arrive once each, and `caller_lost` is reported.
- An unlisted caller is refused on all six calls, before the message is read.
- A stored message of another component, product or scope is refused.
- An action of another component's row is refused.
- A use without `message_id` is refused, and a repeated use is stored once.
- A marked subject is in no file, log line, error, metric or trace, on success and on every failure.
- A table that disagrees with the catalogue leaves the receiver not ready.
- An event without `release` is refused, and so is a new field by an older receiver.
- A receiver is rolled back to a version that lacks a field and an action: no row is marked, and all arrive once after it is updated again.
- The caller is taken off the list and put back: the same.
- The queue is cut for less than the callers' time limit, and the receiver's login to it ends and is renewed: no call fails, and the receiver reaches the queue again.
- Required calls run without a break while the receiver is updated, and again while a node with one copy is drained: none fails.

## Consequences

- One more service for each project to run and alert on, now for every product. While both copies are down, its product records nothing, and its required calls fail. A sign-in is one of them.
- A new queue, a new driver or a new version of our part needs no build and no restart of a product. A security repair of the thin client itself, or of the TLS library under it, still does.
- A product in Go pays one more network step, and no longer needs atoom for audit. The planned emitter without atoom types is not needed any more: a client has none.
- A name that a Go product replaced in its own process before now reaches the receiver first.
- A best-effort call now crosses a network. The product gives it a short deadline, and a revocation never waits for it ([0050](0050-when-a-product-may-use-an-outbox.md)).
- The receiver holds the queue's credential and sees raw subjects. It is as sensitive as the emitting products together.
- The proto, the record format, the writer and the Go library change.

## Which words it overtakes

| Record | Words | Now |
|---|---|---|
| 0040 | The process that serves the contract is a sidecar built in another repository | For a network caller it is `audit-receiver`, built here |
| 0040 | "on a UNIX socket"; the caller is the socket guard's; the component and the release are the serving process's configuration | Also TLS with a token; the component from the list; the release from the event |
| 0002 | The emitter "is a library inside the emitting process, configured by that process" | The library is inside the server: the receiver, or [the server in the program's own process](#where-the-server-is) |
| 0002 | "A product's emitter uses the product's own platform identity", and the emitter "is not a process" | A product proves its identity to the receiver, and only the receiver has one on the queue |
| 0050 | "A refused row is kept, marked and alerted, until a person repairs it or writes it off. The relay does not try it again, and goes on with the other rows." | True for a row that is wrong. A row that is refused because of the service waits and is tried again |
| 0046 | "`metadata.product.version` names the release that sent the record, and not the one that did the action." | For a caller of the receiver it is the release that did the action |
| 0050 | `original_id` names a row that was too old | It may also name a row whose content a person had to correct |
| 0011 | "The emitter asks the block for it before the record leaves the process, so a raw subject never reaches a transport, a spool or the writer." | For a receiver's caller, the raw subject crosses one TLS connection to the receiver first. It still reaches no queue, spool or writer |
| 0011 | "A product's emitter is a declared caller of the block for `Mac`" | The receiver is that caller, or the server in the program's own process |
| 0034 | "A call may carry the message id." | A call to the receiver that carries usage must carry it |
| 0040 | "The Rust twin is out of scope" | The service over the Rust emitter is planned with the first program that needs it |

## Requirement rows

All `planned`. One row is withdrawn: REQ-AUDIT-277, with `superseded_by: REQ-AUDIT-355`.

| Id | Statement |
|---|---|
| REQ-AUDIT-355 | An application MUST report its audit events through `EmitterService`, to its project's `audit-receiver` or, in the cases that 0052 names, to the same server in its own process. |
| REQ-AUDIT-356 | `audit-receiver` MUST refuse, before the message is read, a call without a valid token of a listed caller. |
| REQ-AUDIT-357 | `audit-receiver` MUST NOT start with a list that has a wildcard, a `default` service account or one caller with two components. |
| REQ-AUDIT-358 | `audit-receiver` MUST refuse a stored message that was not built for the caller's component, product and scope. |
| REQ-AUDIT-359 | `audit-receiver` MUST refuse an action whose row names another component than the caller's. |
| REQ-AUDIT-360 | `audit-receiver` MUST refuse a call that carries usage and no message id. |
| REQ-AUDIT-361 | `audit-receiver` MUST NOT be ready until its table is loaded and agrees with the project's catalogue. |
| REQ-AUDIT-362 | `audit-receiver` MUST show its version, its product, its scope and its list of actions. |
| REQ-AUDIT-363 | `audit-receiver` MUST refuse an event that names no release. |
| REQ-AUDIT-364 | A product that calls `audit-receiver` MUST count, for each tenant, the best-effort facts that it lost before a call or that got no answer. |
| REQ-AUDIT-365 | The emitter MUST write a caller's count of lost facts into the record as `caller_lost`, apart from `lost`. |
| REQ-AUDIT-366 | `audit-receiver` MUST NOT write a raw subject to a disk, a log, an error, a metric or a trace. |
| REQ-AUDIT-367 | `audit-receiver` MUST NOT start when it cannot protect its memory. |
| REQ-AUDIT-369 | `audit-receiver` MUST answer success only when its transport holds the caller's message durably. |
| REQ-AUDIT-370 | `audit-receiver` MUST NOT add up the uses of two message ids. |
| REQ-AUDIT-371 | A client of `audit-receiver` MUST send the same message id, time, release and content when it repeats a call. |
| REQ-AUDIT-372 | The contract MUST say for each reason of a refusal whether the row is wrong, the row waits, all rows wait or there was no answer. |
| REQ-AUDIT-373 | A product with stored rows MUST NOT mark a row as refused for a reason that is not the row's own. |
| REQ-AUDIT-374 | `audit-receiver` MUST finish its running calls before it stops. |
| REQ-AUDIT-375 | An installation MUST keep one copy of `audit-receiver` ready during an update and during the drain of a node. |
| REQ-AUDIT-376 | A server that writes events only to the program's log output MUST say at its start that it is not an audit log. |
| REQ-AUDIT-368 | A product pod that calls `audit-receiver` MUST NOT hold a credential of the queue. |
| REQ-AUDIT-398 | `audit-receiver` MUST keep trying to reach its queue for ever, also after its login has ended and been renewed, so that a cut shorter than the caller's time limit fails no call. |

## Build order

1. **Formats, writer and library:** `caller_lost`, `Event.Release`, vectors. Released first, so that writers are ready.
2. **Contract and block:** the two proto fields, an emitter for each caller, the new refusals, the kit's cases.
3. **The program `audit-receiver`:** TLS and token, the list, table and catalogue, health and version, memory protection, the queue.
4. **Pseudonyms through the seal host.**
5. **The thin client:** one small Go module without atoom, with the generated client, the reasons with their kinds, and the reading of the error detail without a second copy of atoom's generated type, because two copies of one proto type in one program conflict. The client rules are test cases for any language.
6. **Image, reference page, runbook, the tests above** across two versions, and a measurement in a cluster.

## Roads not taken

- **A helper in each product pod.** The queue's password is in every pod.
- **The library in Go products and the receiver for the others.** Saves the network step, and keeps two ways to build, test and explain, and a build of each Go product for every change behind the emitter.
- **Some programs keep the library for good.** Spares the key and sign-in paths a change, and keeps two ways for ever. The server in the same process gives them the one contract without a network step.
- **One receiver for all products.** One fault or one bad update stops every product's audit.
- **A receiver that stores events itself and sends them later.** It would be a second store of records and of raw subjects, to protect, back up and empty.

## The maintainer's choices

Accepted on 2027-01-01, each against the other way:

1. **A person's identifier may travel to the receiver before it is replaced,** on the conditions [above](#a-persons-identifier). Not: the receiver refuses an event with a subject. Then a product that signs people in could not use it.
2. **An event without usage may come without an id.** Not: every call needs one. Money is safe either way, and the client rules make an id for a required call.
3. **The list of actions is the table file, checked against the catalogue.** Not: first `table` in `AuditCatalogue`, then that alone. That comes when the generator moves here.
4. **The release is a field of each event.** Not: the receiver's setting. Each product release would have to reach the receivers too.
5. **The product's count of lost facts is in the record, as `caller_lost`.** Not: only in the product's metrics. The log should say what was lost ([0005](0005-the-security-class.md)).
6. **Every program moves to the contract,** the host of the keys and the sign-in included. Not: some keep the library.
