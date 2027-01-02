# When not to use it

audit is early. This page says when to take something else, and what.

## Not yet, or not at all

| Your case | Take instead |
|---|---|
| **You must keep production records now.** The wrapped keys cannot yet be backed up and restored | Your current audit log, or object storage with a retention lock |
| **You need to search or read records.** There is no search. An operator can open a sealed (encrypted) record, one entry at a time, with [a command](runbooks/open-an-entry.md) that leaves a record of who did it and why | A log database or a SIEM |
| **You need proof against the person who runs the system.** There is no outside witness yet. Whoever controls the signing key can sign a rewritten log. You notice it only from the first checkpoint (a signed state of the log) that you kept | A transparency log with outside witnesses, or a service run by a second party |
| **You need a SIEM.** audit finds no threats and raises no incidents. Export to a SIEM is planned | A SIEM |
| **You want application logs, metrics or traces.** | OpenTelemetry and a log store |
| **You want bills.** audit holds no price, plan, balance or invoice. Totals are planned | A billing or metering product |
| **You want to stop an action over a limit.** audit writes down after the work | [quota](https://github.com/truvity/quota) |
| **You want sign-in or a key store.** | An identity provider, a key service |
| **You do not want to move your code later.** A product uses the emitter library today. Planned: a service, `audit-receiver`, takes the library inside it, and a product holds a thin client instead. A program that calls the library may do so until it moves ([Emitters](reference/emitters.md)) | Wait for the service |
| **Your programs are not in Go or Rust.** The service for all languages is planned | Wait, or serve the [emitter service](reference/emitter-block.md) yourself from a Go process |
| **You need a ready deployment.** There is no chart, no telemetry of the writer, and no reader | Wait |
| **You need a certificate of compliance.** The [profiles](reference/compliance-profiles.md) are an engineering reading of some clauses, not legal advice, and audit does not check them yet | Your auditor |

## Two limits that stay by design

- The kind of action, the customer, the type of actor, the time and the outcome are not encrypted. Whoever runs the system can read them.
- A check that says `ok` says that the copy is consistent and signed. It does not say that every action was reported. A best-effort security record can be lost when the queue is full. The loss is counted.
