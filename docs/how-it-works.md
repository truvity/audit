# How audit works

audit writes down, after the work, what happened and what was used. This page follows a record from your product to the log, one picture for each case.

**How to read the pictures.** A solid line is released. A dashed line is planned. Blue is audit, amber is [quota](https://github.com/truvity/quota), pale green is an [atoom](https://atoom.id) driver, and everything else has no colour. The numbers are the steps under the picture. Dimmed parts take no part in that case. The [glossary](reference/glossary.md) explains the terms.

## Two kinds of record

The two kinds fail in different ways.

- **A security record** says what happened: a sign-in, a grant, a change, a refusal. It is an [OCSF](https://schema.ocsf.io/) event. A best-effort record may be lost when the queue is full, but the loss is counted. audit never blocks an action that does not need its record.
- **A usage record** says what was used: a meter (a thing that you count), a unit and an amount, for a customer and a product, and for an organisation when the product knows it. It is a [CloudEvents](https://cloudevents.io/) event. A usage record is never dropped. The action fails when the record is not accepted.

Each kind has its own log. A log is a [`tlog-tiles`](https://c2sp.org/tlog-tiles) log in your storage: written once, signed for each batch of records, and encrypted with a separate key for each customer. audit reaches queues, storage and keys through [atoom](https://atoom.id).

## The parts

| Part | Where it runs | Its job | State |
| --- | --- | --- | --- |
| The audit library (the emitter) | Inside a product in Go or Rust, or in a Go process that serves the [emitter service](reference/emitter-block.md) | Builds one message from one call and sends it to the queue | Released |
| Queue | A server that you run, such as NATS | Keeps each message until the writer has stored it | Released: the driver for NATS |
| `audit-writer` | One for each product | Checks, drops repeats, writes the logs. It cannot decrypt what it wrote | Released |
| `audit-seal` | One for each installation | Holds the keys. Encrypts ("seals") records, signs the logs, makes pseudonyms. It decrypts a record for nobody yet | Released |
| `audit-writer verify` | On the auditor's own computer | Checks a copy of a log against its signatures | Released |
| `audit-receiver` | A service that a product in any language reports to | Checks who calls, builds the record, sends it to the queue | Planned |
| Indexer and reader | A search index and the API that people and billing ask | Search and open records | Planned |
| Witness | Outside the installation | Signs the log as a second party | Planned |

## Quota and audit together

### Limited and billed

One paid action, from the question to the log. **State: released** up to the usage log. Nothing makes a bill yet: that is [planned](#make-the-bill).

![A Go product asks quota, does the work, and sends a usage record through a queue to audit-writer. audit-seal seals it, and audit-writer writes the usage log. Nothing makes a bill yet.](images/limited-and-billed.svg)

1. **Product:** asks the quota library inside it: may this customer do one more?
2. **quota library:** adds one to the customer's counter, and refuses at the limit, in one write.
3. **Product:** does the work.
4. **Product:** sends one usage record to the queue with the audit library. If the queue does not take it, the call fails.
5. **audit-writer:** takes it, checks it and drops a repeat.
6. **audit-seal:** seals it with the customer's key.
7. **audit-writer:** writes the use to the usage log and the event to the audit log.

Only the product knows whether the work was done, so it asks first and records after. quota and audit do not call each other.

## Write it down

### Someone signs in

A security record with a person in it. **State: released**, for Go and Rust only.

![A product asks audit-seal for a pseudonym, sends the record through the queue, and audit-writer writes it to the audit log. If the queue does not take the record, the sign-in is refused.](images/sign-in.svg)

1. **Product:** tells the audit library that this person signed in.
2. **Audit library:** asks audit-seal for a pseudonym, a stand-in for the name. The name does not reach the queue.
3. **Product:** sends the record with the call that waits until the queue holds it. If the queue does not take it, the call fails, and the product refuses the sign-in.
4. **audit-writer:** takes it and checks it.
5. **audit-writer:** writes it to the audit log, sealed.

A product that holds a pseudonym key of its own may replace the name itself and send the pseudonym. See [a ready pseudonym](reference/emitters.md#a-ready-pseudonym).

### The same message comes twice

Stored once, counted once. **State: released.**

![A product sends a use again with the same id, and audit-writer keeps it once.](images/same-twice.svg)

1. **Product:** gets no answer, so it reports the use again with the same message id.
2. **Audit library:** sends it again.
3. **audit-writer:** remembers every id for 14 days and drops the second one.
4. **The log:** has it once.

This works only with an id that the product makes once and keeps.

### A message is wrong

Put aside, not lost. **State: released.**

![audit-writer takes a faulty message from the queue and puts it into quarantine in the bucket. The other messages go on.](images/wrong-message.svg)

1. **audit-writer:** takes a message with a fault, for example an unknown action, or a time more than 14 days old.
2. **audit-writer:** puts the whole message, sealed, into quarantine (a place for refused messages) with the reason.
3. **Queue:** hears "done", so one bad message does not hold up the others.
4. **An alert:** tells people to look.

No tool brings a refused message back yet. That tool is planned. A message of a customer who has [left](#a-customer-leaves) is different: its content is not kept. See [handle refused messages](runbooks/handle-quarantine.md).

### The writer or the queue is down

Products go on as long as they can. **State: released.**

![The queue keeps messages while audit-writer is down. When the queue is down, a call that needs a record fails.](images/writer-or-queue-down.svg)

1. **Writer down:** the queue keeps the messages. Products go on and notice nothing.
2. **Writer back:** it takes everything that waited. What it wrote before, it stores only once.
3. **Queue down:** a call that needs a record fails.
4. **Queue down:** a product that keeps the use in its own database reports it later.

A message that waits longer than 14 days goes to quarantine. See [when the writer or the queue is down](runbooks/writer-or-witness-outage.md).

### A use is reported late

The product could not report for days. **State: released.**

![A product sends a use that it kept in its database, up to 13 days later. A person repairs one that is older.](images/late-use.svg)

1. **Product:** kept the use as a row in its own database, written in the same step as the work.
2. **Product:** sends it later with the time when it happened, up to 13 days after.
3. **audit-writer:** takes it and stores it with that time.
4. **Later than 13 days:** the audit library refuses it. A person makes a repair through the product: a new message that names the old one.
5. **The log:** holds the repair. The product does not ask quota again, because the use was allowed when it happened.

## Check it

### Prove that the log was not changed

**State: released** for the check of a copy. The witness is planned.

![audit-writer verify checks a copy of the log with the public key of the log, on your own computer. A witness, which is planned, would sign the same points.](images/prove-the-log.svg)

1. **You:** copy the files of one log.
2. **audit-writer verify:** computes the fingerprints of the entries again and compares them with the signed points. It needs no network and no key that decrypts.
3. **Public key:** you take it from somewhere other than the bucket.
4. **Witness** (planned): signs the same points from outside. Then the owner of the log cannot show two versions of it.

Who notices a change today is a person who holds a copy and the public key. A changed or missing entry is refused. A log that was cut back to an older, shorter state passes, because that state was signed too. The holder of the signing key can also write another history that passes. To catch both, [keep a checkpoint](runbooks/verify-a-log.md#keep-a-checkpoint-for-the-next-run) (a small signed file) after each good check, and put it into the next copy. See [`audit-writer verify`](reference/audit-verify.md).

### A customer leaves

Stop the use of that customer's keys, and keep the log. **State: released.** Deleting the keys is planned.

![A reviewed list tells audit-seal to refuse the customer's keys. Deleting the keys is planned. The log in the bucket stays whole.](images/customer-leaves.svg)

1. **A reviewed list:** names the customer who left. From then on audit-seal refuses that customer's keys.
2. **The keys** (planned): are deleted from the store of keys.
3. **The log:** stays whole and can still be checked.

Once the keys are deleted, and while the customer stays on the list, those records cannot be decrypted again.

## Planned

None of the three cases below is released.

### A product reports a use, in any language

**State: planned.** A product sends its report to one service, `audit-receiver`, with a small client. The service says yes only when the queue holds the message. Until then, a product in Go or Rust uses the audit library.

![Planned: a product's small client reports to audit-receiver. The receiver puts the message in the queue and audit-writer writes it.](images/product-reports.svg)

1. **Product:** does the work and stores "one used" in its own database, in one step.
2. **Client:** reports it a moment later, with an id that is made once and never changes.
3. **audit-receiver:** checks who calls, builds the record, and says yes only when the queue has it.
4. **audit-writer:** takes it and checks it.
5. **audit-writer:** writes it to the logs.

### An auditor searches

**State: planned.** Who did what, and when.

![Planned: an indexer fills a search index from the log. The auditor asks the reader, which searches the index and opens the record.](images/auditor-searches.svg)

1. **Indexer:** reads new entries of the log.
2. **Indexer:** fills the search index.
3. **Auditor:** asks the reader.
4. **Reader:** searches the index.
5. **Reader:** fetches the record itself from the log.
6. **audit-seal:** opens it, only if this person has the right.

### Make the bill

**State: planned.** What did this customer use?

![Planned: billing asks the reader for totals. The reader reads the usage log and has audit-seal open the records.](images/make-the-bill.svg)

1. **Billing:** asks for the totals of one customer and one month.
2. **Reader:** reads the usage log itself, not the search index.
3. **audit-seal:** opens the records, if billing has the right.
4. **Reader:** counts each use once and answers with one total for each meter (a thing that you count).
5. **Billing:** applies its own prices.

audit knows no price.

## More

- [What is protected and what is not](what-is-protected.md)
- [Decision records](decisions/README.md): why audit is built this way.
