# How audit works, case by case

audit writes down after the work: what happened, and what was used. [quota](https://github.com/truvity/quota) answers before the work: may this customer do one more? This page shows audit's path, one picture for each use case.

**How to read the pictures.** Green is audit, yellow is quota, pink is an [atoom](https://atoom.id) driver, white is everything else. A dashed box is planned. The numbers are the steps written under the picture. Dimmed parts take no part in that case.

**State words.** *Released*: in a release of audit. *Partly released*: some steps work today, and the text says which do not. *Planned*: not released. [The plan](plan.md) says what comes next.

## Who does what

| Part | Where it runs | Its job | State |
| --- | --- | --- | --- |
| Emitter | Inside a product in Go or Rust, or in a helper that serves the [emit service](reference/emitter-block.md). Planned: inside `audit-receiver` | Builds one message from one call and sends it to the queue | Released |
| Thin client | Inside a product in any language | Calls the emit service of the receiver. Generated from the contract | Planned ([record 0052](decisions/0052-audit-receiver-the-service-every-product-reports-to.md)) |
| `quota-sidecar` (from quota) | In the pod of a product that is not in Go or Rust | Serves the emit service on a local socket. Supported until its users have moved to the receiver | Released |
| `audit-receiver` | Outside the product's pods, one for each product | Checks who calls, builds the record, sends it to the queue | Planned ([record 0052](decisions/0052-audit-receiver-the-service-every-product-reports-to.md)) |
| `audit-writer` | One for each product | Checks, drops repeats, writes the logs. Cannot open what it wrote | Released |
| `audit-seal` | One for each installation | Seals, signs and makes pseudonyms. Opens a record for nobody today | Released |
| Indexer and reader | One for each installation | Fill a search index, answer people and billing | Planned |
| `audit verify` | On the auditor's own computer | Checks a log against its signatures. Today the command is `audit-writer verify` | Partly released |
| Witness | Outside the installation | Signs the same points as a second party | Planned |

## Quota and audit together

### Limited and billed

The full path of one paid action. **State: Released** up to the usage log. Nothing makes a bill yet: reading the log for one is [planned](#make-the-bill).

![A Go product asks quota, then sends a usage record through a queue to audit-writer, which has audit-seal seal it and writes the usage log.](images/limited-and-billed.svg)

1. **Product:** asks the quota library inside it: may this customer do one more?
2. **quota library:** adds one to the customer's counter, and refuses at the limit, in one write.
3. **Product:** does the work.
4. **Product:** sends one usage record to the queue with the emitter library. If the queue does not take it, the call fails.
5. **audit-writer:** takes it, checks it and drops a repeat.
6. **audit-seal:** seals it with the customer's key.
7. **audit-writer:** writes the use to the usage log and the event to the audit log.

Only the product knows whether the work was done, so it asks first and records after. quota and audit do not call each other.

Planned: the product sends step 4 through [`audit-receiver`](#a-product-reports-a-use).

## Write it down

### A product reports a use

A paid action, the normal way for every product, in Go or any other language. **State: Planned** ([record 0052](decisions/0052-audit-receiver-the-service-every-product-reports-to.md)).

![A product's thin client reports to audit-receiver, which is planned. The receiver puts the message in the queue and audit-writer writes it.](images/product-reports.svg)

1. **Product:** does the work and stores "one used" in its own database, in one step.
2. **Thin client:** reports it a moment later, with an id that is made once and never changes.
3. **audit-receiver:** checks who calls, builds the record, and says yes only when the queue has it.
4. **audit-writer:** takes it and checks it.
5. **audit-writer:** writes the use to the usage log and the event to the audit log, sealed by audit-seal.

**Today** there is no receiver and no thin client. A product in Go or Rust links the emitter library, which builds the message and sends it to the queue itself; if the queue does not take it, the call fails. A product in another language calls the emit service of `quota-sidecar`, on a local socket in its pod. Both are released. A program that calls the library may do so until it moves, and so may a product that reports through a helper in its pod. Their records do not change with the move.

See [emitters](reference/emitters.md) and [the usage event](reference/usage-event.md).

### The receiver in short

**State: Planned** ([record 0052](decisions/0052-audit-receiver-the-service-every-product-reports-to.md)).

- **One copy always answers.** There are two copies, on different nodes. An update starts a new copy and waits until it is ready before it stops an old one, and a drained node never takes the last one. A copy that stops finishes the calls it has.
- **It stores nothing.** A yes means that the queue holds the message.
- **The same server can run inside the program's own process,** over a connection in memory, in two cases: a program that the receiver needs for its own work, such as the host of the keys; and an installation with no place for a service that runs all the time, such as a function or a single host. Such a program is still rebuilt for changes of audit. This shape lasts: it is no step on the way to the receiver.

A refusal names a reason, and the reason says what to do with a stored row:

| Kind | Example | What the product does |
| --- | --- | --- |
| The row is wrong | It is too old | Marks the row, raises an alert, goes on with the others |
| This row waits | An action that the receiver's table does not have yet | Keeps the row, raises an alert, goes on, tries it again every hour |
| All rows wait | The caller is not on the receiver's list | Stops sending, raises an alert, tries one row every 5 minutes |

A reason that the product does not know means: this row waits. No answer is not a refusal: the same row goes again soon.

The receiver and quota never call each other: see [quota's architecture](https://github.com/truvity/quota/blob/master/docs/architecture.md).

### Someone signs in

A security record with a person in it. **State: Released.**

![A product asks audit-seal for a pseudonym, sends the record through the queue, and audit-writer writes it to the audit log.](images/sign-in.svg)

1. **Product:** tells its emitter that this person signed in.
2. **Emitter:** asks audit-seal for a pseudonym. The name does not reach the queue.
3. **Product:** sends the record with the call that waits until the queue holds it. If the queue does not take it, the call fails, and the product refuses the sign-in.
4. **audit-writer:** takes it and checks it.
5. **audit-writer:** writes it to the audit log, sealed.

This works in Go and Rust only. `quota-sidecar` cannot reach audit-seal, so it refuses a record that names a person.

Planned: with [`audit-receiver`](#a-product-reports-a-use) it works in every language. The name then travels once, over TLS, from the product to the receiver, which replaces it. It still reaches no queue and no writer. A product that holds a pseudonym key of its own may instead replace the name itself and send the pseudonym ([record 0054](decisions/0054-a-caller-may-replace-a-persons-identifier-itself.md)).

### The same message comes twice

Stored once, counted once. **State: Partly released.** The writer drops the repeat today. `audit-receiver` is planned.

![A product sends a use again with the same id, and audit-writer keeps it once.](images/same-twice.svg)

1. **Product:** gets no answer, so it reports the use again with the same id.
2. **audit-receiver:** sends it again.
3. **audit-writer:** remembers every id for 14 days and drops the second one.
4. **The log:** has it once.

This works only with an id that the product makes once and keeps.

### A message is wrong

Put aside, not lost. **State: Released.**

![audit-writer takes a faulty message from the queue and puts it into quarantine in the bucket.](images/wrong-message.svg)

1. **audit-writer:** takes a message with a fault, for example an unknown action, or a time more than 14 days old.
2. **audit-writer:** puts the whole message, sealed, into quarantine with the reason.
3. **Queue:** hears "done", so one bad message does not hold up the rest.
4. **An alert:** tells people to look.

A tool that restores a refused message is planned. There is none today. A message of a customer who has [left](#a-customer-leaves) is the exception: its content is not kept. See [handle quarantine](runbooks/handle-quarantine.md).

### A use is reported late

The product could not report for days. **State: Released.**

![A product sends a use that it kept in its database, or a person repairs one that is too old.](images/late-use.svg)

1. **Product:** kept the use as a row in its own database, written in the same step as the work.
2. **Product:** sends it later with the time when it happened, up to 13 days after.
3. **audit-writer:** takes it and stores it with that time.
4. **Later than 13 days:** the emitter refuses. A person makes a repair through the product: a new message that names the old one.
5. **The bill:** counts a repair in the period in which the repair is recorded.

A use that arrives more than 72 hours late is also counted in the period when it was recorded, and marked. This and step 5 are rules for the reader, which is planned. A repair does not ask quota again: the use was allowed when it happened. Only some actions may wait in a database: see [record 0050](decisions/0050-when-a-product-may-use-an-outbox.md).

### audit-receiver is down

No pod can report for a while. **State: Planned.**

![A product cannot reach the receiver. It either keeps the use in its database or refuses the action.](images/receiver-down.svg)

1. **Use stored first:** the use waits in the product's database. The customer notices nothing, and the product sends it later with the same id.
2. **Use not stored first:** the product must refuse every action that needs a record.

So a product that stores the use first can go on while the receiver is down. Some actions, such as giving a right, keep waiting for the record and fail ([record 0050](decisions/0050-when-a-product-may-use-an-outbox.md)).

### The writer or the queue is down

Products go on as long as they can. **State: Partly released.** `audit-receiver` is planned.

![The queue keeps messages while audit-writer is down. When the queue is down, products cannot send.](images/writer-or-queue-down.svg)

1. **Writer down:** the queue keeps the messages. Products go on and notice nothing.
2. **Writer back:** it takes everything that waited. What it wrote before, it stores only once.
3. **Queue down:** a call that needs a record fails.
4. **Queue down:** a product that keeps the use in its own database reports it later.

A message that waits longer than 14 days goes to quarantine. See [writer or witness outage](runbooks/writer-or-witness-outage.md).

## What the writer does with each batch

A batch closes at 256 messages, or 5 seconds after its first one. The queue hears "done" only at the very end.

1. Take messages from the queue.
2. Check each one, and drop repeats by message id.
3. Have audit-seal seal each record with the customer's key. Put a wrong message in quarantine.
4. Write the usage log, then the audit log.
5. Save the writer's state.
6. Write the checkpoints that audit-seal signed.
7. Tell the queue: done.

If the writer stops halfway, the queue sends the messages again. The writer finds what it already wrote and stores each record once ([writer state](reference/writer-state.md)).

## Read and check

### Make the bill

What did this customer use? **State: Planned.**

![Billing asks the reader for totals. The reader reads the usage log and has audit-seal open the records.](images/make-the-bill.svg)

1. **Billing:** asks the reader for the totals of one customer and one month.
2. **Reader:** reads the usage log itself, not the search index.
3. **audit-seal:** opens the records, if billing has the right.
4. **Reader:** counts each use once and answers with one total for each meter.
5. **Billing:** applies its own prices.

The bill does not come from quota's counters. audit knows no price.

### An auditor searches

Who did what, and when. **State: Planned.**

![An indexer fills a search index from the log. The auditor asks the reader, which searches the index and opens the record.](images/auditor-searches.svg)

1. **Indexer:** reads new entries of the log.
2. **Indexer:** fills the search index.
3. **Auditor:** asks the reader.
4. **Reader:** searches the index.
5. **Reader:** fetches the record itself from the log.
6. **audit-seal:** opens it, only if this person has the right.

The first indexer and reader run inside another product today, and are to move here. See [the reader API](reference/reader-api.md).

### Prove that the log is honest

Nothing was changed or removed. **State: Partly released.** The check works today on a copy of a log's files; the program `audit` and the witness are planned.

![audit verify reads the log in the bucket and checks its signed points.](images/prove-the-log.svg)

1. **audit verify:** reads the log and computes its fingerprint again. It needs no key that opens records.
2. **Signed points:** must match. A changed or missing entry breaks the match.
3. **Witness:** signs the same points from outside. Then the owner of the log cannot show two versions of it.

Today the command is `audit-writer verify`, which checks a copy of a log's files, and the witness is not built. See [`audit verify`](reference/audit-verify.md).

### A customer leaves

Destroy the key, keep the log. **State: Partly released.**

![A reviewed list tells audit-seal to refuse the customer's keys. The log in the bucket stays whole.](images/customer-leaves.svg)

1. **A reviewed list:** names the customer who left. From then on audit-seal refuses that customer's keys. Released.
2. **The keys:** are deleted from the store of keys. Planned.
3. **The log:** stays whole and can still be checked. Once the keys are deleted, and while the customer stays on the list, those records cannot be opened again.

See [record 0048](decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md).

## About these pictures

`tools/diagrams/generate.py` writes the SVG files in `docs/images/`. It needs Python and nothing else: `just diagrams`. Change a picture there, never in the SVG, and keep the numbers of the steps here the same.

## Read next

- [The plan](plan.md)
- [Decision records](decisions/README.md)
- [Reference](reference/README.md)
- [Runbooks](runbooks/README.md)
