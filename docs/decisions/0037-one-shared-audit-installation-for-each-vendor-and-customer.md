# 0037. One shared audit installation for each vendor and customer

Status: proposed, 2026-12-12 (the maintainer's direction; this is a design note and a draft, with no build yet, some questions are decided, and the others in section 9 are open). When it is accepted it partly supersedes [0002](0002-pieces-and-holders.md) and [0012](0012-search-and-the-reader-api.md), and their Status lines change then. They are not edited now.

## 1. Context and decision

### Context

Each emitting product has its own writer, and the writer seals records into a write-once archive ([0002](0002-pieces-and-holders.md), [0008](0008-the-log.md)). That part works and does not change.

People need to search those archives. Search needs an index ([0012](0012-search-and-the-reader-api.md)). Today the design says **one index per scope, partitioned by project and log kind**, with one indexer per scope. It does not say where the index runs or who operates it. The first indexer and reader are built inside the identity product, which is a neighbour and not a piece of this repository ([plan](../plan.md), step 3). So the index sits beside one product, and the people who run that product can reach it.

Three needs push against that:

- An investigator must be able to trust what the index shows. The people who operate the audited product must not be able to change it.
- A person acts in several products. An investigation needs one timeline of that person, not one search per product.
- A customer has its own rules for where its records live and how long they stay. One customer's rules must not apply to another.

### Decision (proposed)

- **Each emitting project keeps its own writer.** It seals and writes to its own write-once archive. Nothing changes here: the bucket, the log keys, the stream and the fence are as in [0002](0002-pieces-and-holders.md) and [0008](0008-the-log.md).
- **One shared audit installation for each vendor and customer.** It holds three things: an indexer that reads the archives of the projects of that vendor and customer, an index database (PostgreSQL), and a search API.
- **The index database is rebuilt from the archives by `audit reindex`.** It is not backed up ([0012](0012-search-and-the-reader-api.md)).
- **A product holds no audit index.** The writer's lease is meant to stay in the product's additional database for now, and it may move into the audit installation later (open question 6). **The lease store for that database does not exist yet: it is a prerequisite** (section 4, "The writer's lease store").

### What "installation" means here

In this note an **audit installation** is the set of processes and stores that serve one scope's search: indexer, index database, reader and front. It is not the `--installation` flag of `audit-seal`, which names a project inside an environment ([0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)).

### Scope, vendor and customer

[0003](0003-the-neutral-model.md) defines the **scope** as the unit of keys and policy, with one audit for each scope, and a tenant that belongs to one scope. The proposal maps one **vendor and customer pair to one scope**. Then the model already says what we want: one set of keys, one policy, one audit, and a project for each product that emits for that pair. What is new is only where the scope's search runs, and who may operate it. This is decided (section 9, question 1).

### Why

| Reason | How the design gives it |
|---|---|
| Independence from the audited product | The index and the search API run in an installation that no product operator administers. The product has no credential on them. The index is never evidence: a record is read from the archive with its inclusion proof ([0012](0012-search-and-the-reader-api.md), `Get`), so an investigator who opens a record does not rely on the index row, and a changed row does not change what the archive holds. |
| One timeline of a person across products and installations | One index holds the projects of the pair, so one query spans them. The pseudonym is made under the tenant's key of the scope ([0011](0011-evidence-encryption-and-pseudonyms.md)), but its input starts with a label that each product sets ([0018](0018-the-pseudonym-domain-label-is-the-products.md)). Two products with different labels give different pseudonyms for one person, so the reader joins them on demand, per investigation, and the join is logged (decided, section 9, question 4). |
| Per-customer separation, residency and retention | One customer has its own archives, its own index database, its own keys and its own retention. A customer's data never shares a database or an index with another customer. The index holds no opened record content (decided, section 9, question 10), so it may run on the shared cluster. |

### Not chosen

| Road | Why not |
|---|---|
| An index inside each product | The product's operators administer it. There is no single timeline of a person. Every product repeats the indexer and the database. |
| One installation for each vendor | It mixes customers in one index and one set of keys. Separation and residency would rest on row filters alone. |
| One installation for the whole group | The same, for every vendor and customer at once. It is the road that [0002](0002-pieces-and-holders.md) already refused as "one audit for a whole installation". |

## 2. Components and data flow

```mermaid
flowchart LR
    subgraph P1["Project A (per product, per vendor and customer)"]
        E1[Emitter in the product] --> S1[Project stream]
        S1 --> W1[Writer + seal host]
        W1 --> A1[(Archive A, write-once)]
    end
    subgraph P2["Project B"]
        E2[Emitter in the product] --> S2[Project stream]
        S2 --> W2[Writer + seal host]
        W2 --> A2[(Archive B, write-once)]
    end
    subgraph AI["Audit installation (one per vendor and customer)"]
        IX[Indexer] --> DB[(Index database, PostgreSQL)]
        DB --> RD[Reader: search API]
        RD --> FR[Front]
    end
    A1 -- read: target role, audit/ prefix --> IX
    A2 -- read: target role, audit/ prefix --> IX
    W1 -. Open under evidence, via seal host .- IX
    FR --> VS[Vendor staff]
    FR --> CA[Customer auditors]
```

| Piece | Runs in | Holds | Built today |
|---|---|---|---|
| Emitter | the product's process | nothing of audit's | yes, Go and Rust ([emitter/](../../emitter/README.md)) |
| Project stream | the product's platform | messages until the writer acknowledges | transports are atoom's |
| Writer and its seal host | the product's side, one pair for each project | the project's write credential; the seal host's keys | the code is in [writer/](../../writer/README.md) and [seal/](../../seal/README.md); the writer that runs is still the identity product's |
| Archive | one bucket for each project | the write-once log, `audit/` and `usage/` prefixes | the layout is built ([log layout](../reference/log-layout.md)) |
| Indexer | the audit installation | a read credential on each archive, the write credential on the index, `Open` under `evidence` | not in this repository; the first one is inside the identity product |
| Index database | the audit installation | structured fields of the `audit` logs that are sealed or pseudonymous: no record content | the SQLite driver is atoom's; the `postgres` driver is planned ([0012](0012-search-and-the-reader-api.md)) |
| Reader (search API) | the audit installation | a read-only credential on the index and the archives; `Open` under `evidence` at query time, under the call's grant | not in this repository |
| Front | the audit installation | nothing; it parses internet input | not built ([0014](0014-the-front-the-console-page-and-audit-verify.md)) |

Facts of the flow that the code and records fix today:

- **The indexer follows each log by checkpoint.** It checks each checkpoint's signature and consistency, then reads the entries up to its size ([0012](0012-search-and-the-reader-api.md)). It indexes only the `audit` log. The `usage` log and the `billing/` prefix have no index.
- **The index lags the log by a few seconds** by design: the seal interval plus the indexer's pass.
- **The writer needs nothing from the index.** It does not wait for it and does not hold its credential ([0002](0002-pieces-and-holders.md), roads not taken).
- **One indexer runs for each scope and takes no lease.** Indexing is idempotent by the record's hash ([0012](0012-search-and-the-reader-api.md)).

## 3. Identity and access to search

Search is reached only through the audit installation's front and reader. The reader decides every call with Cedar and applies the result as a mandatory filter ([0013](0013-access.md)). The bindings of 0013 are the team and the auditor of a project, and the scope auditor.

| Who | Signs in through | Gated by | Status |
|---|---|---|---|
| The vendor's staff | the vendor's staff realm in the identity system that trusts consoles holding customer data, with the platform's session service in front as the site's sign-in | a group or role of that realm, mapped to the scope auditor binding of this pair | The path is settled: the search shows customer data, so it is not the employee identity provider that technical services use. **Open:** the mapping of a realm group or role to the binding. |
| The customer's own auditors | the customer's staff realm, which lives in that customer's own identity installation | a role of the realm, mapped to the auditor binding of this pair and to the customer's own tenant | Only a regulated customer has such a realm. **Open:** a customer-auditor path for any other pair. **Open:** the mapping of the role to the binding and to the tenant. A session site may have more than one issuer client and its own policy bundle, so a second token source fits. |
| A product's services | nothing | no binding | By design, no product service reads the index. The principal types of the Cedar schema are not written yet ([0013](0013-access.md), open). |

What the repo does show, and what it leaves open:

- **A token whose audience is not the front's registered client is refused**, and a token for one scope's audit cannot be used for another's ([0013](0013-access.md)). In this design the audience is the audit installation's client, one for each installation. **Open:** the audience and client names, who registers them, and the principal types of the Cedar schema. It is one audience for the audit search, apart from any product's, because a token carries one audience. The identity side registers a client on request.
- **The tenant claim decides what a customer sees.** A tenant reads its own records, and only under grants for its own tenant ([0013](0013-access.md)).
- **Two checks must fail before a wrong read.** The reader's decision, and the stores below it: row-level security on the index, the bucket's access control, and the seal host's rules ([0013](0013-access.md)). The audit installation adds one more wall: no product credential reaches the index, because the database accepts only the indexer, the reader and the migration role, by certificate ([0012](0012-search-and-the-reader-api.md)). A network policy admits only those pods. **To verify:** who can issue client certificates in the audit namespace. Today a namespace can issue from its own issuer, and the database-role guard only reports. "Only the indexer, the reader and the migration role" holds only if issuance is closed, and that is the deployment's.
- **How a search runs.** The reader decides the grant, filters the index on the structured fields it holds (section 4), and returns rows that name their log entry. It opens a record only to show it (the `full` view, `Get`, an export), through the project's seal host and under the grant, and `Get` returns the canonical bytes with their inclusion proof ([0012](0012-search-and-the-reader-api.md)). **Word search over record content is not offered.**
- **Joining a person across products.** The reader joins the pseudonyms of one person on demand, for one investigation, and logs the join. **To verify:** that this stays inside the rule of [0011](0011-evidence-encryption-and-pseudonyms.md) that only the tenant's own audit role reverses a pseudonym and that the operator cannot. Who may ask for a join is not shown in the repo.
- **Every read is audited**, with the rule that granted it ([0013](0013-access.md)). Where that record goes is open question 7: the audit installation reads the archives and also writes its own reads.
- **The seal host's second check on `Open` is still open** ([0013](0013-access.md)). A compromised reader that asks for the right tenant can open that tenant's records. That gap is larger when one reader holds many projects, and the reader now opens records at query time. It must be decided with the grant for the indexer and the reader.

## 4. Where it runs and stores

### The index database

- It runs in the audit installation's own namespace on a shared Kubernetes cluster, as a PostgreSQL in the `cnpg` mode of [0012](0012-search-and-the-reader-api.md). The same record offers `rds`, `aurora` and `external` for other shapes.
- One database for one vendor and customer. No other customer's rows are in it.
- **Not backed up.** The cost of losing it is the time of a rebuild (section 6).
- Two roles: the indexer writes, the reader reads. A migration role owns the tables ([0012](0012-search-and-the-reader-api.md)).
- **Where.** The index runs in the platform's single region on a shared cluster, as product databases do. This is settled for a regulated customer too, because the index holds no opened content (decided, section 9, question 10).

#### What the index holds

Only fields that are sealed or pseudonymous, in typed columns:

| Column | Content |
|---|---|
| Time, recorded at | when the action happened, and the writer's stamp |
| Project, log kind, log, tenant | where the entry lives |
| Action, class, activity, outcome | what happened, and how it ended |
| Actor | the actor's pseudonym, never a name |
| Object | the target's identifier, as the catalogue declares it |
| Record id, trace id, request id | the joins to other records and to a trace |
| Entry position | the log and the entry in the archive, so the reader can fetch and open it |

There is **no copy of the record, no full-text table over record content, and no attribute table of content fields.** This overtakes the parts of [0012](0012-search-and-the-reader-api.md) that store the record once and a full-text table over the searchable fields; the record is opened from the archive at query time instead.

- **The indexer still opens each record once**, through the seal host, to read the action, the actor and the object, because the entry's clear envelope holds only the id, time, tenant, class, outcome and actor type, and leaves out the action ([0011](0011-evidence-encryption-and-pseudonyms.md)). It keeps only the fields above. **To verify:** that the envelope has nothing more, and that an object identifier is never personal data. The catalogue must declare which paths are indexable ([0012](0012-search-and-the-reader-api.md)).
- **A pseudonym links one person's records within one month only** ([0011](0011-evidence-encryption-and-pseudonyms.md)). A search for a person across months, or across products, goes through the join of section 3.

### The archives

An archive is a project's bucket. It belongs to one project and is written by that project's writer only ([0003](0003-the-neutral-model.md), [0010](0010-lock-modes-retention-and-compliance-floors.md)). Where the buckets live:

| Customer | The primary archive | The vault |
|---|---|---|
| A regulated customer | in that customer's own environment account, under Object Lock | the customer's vault account holds only a locked replica and backups. No writer or reader role works there, and workloads have no read path to it: only a break-glass restore. |
| Any other customer | in the shared environment account | not used |

The indexer reads the primary archive and never the replica.

- **Lock mode.** Governance until the security policy sets a retention period, then compliance. **Compliance is audit's requirement**, pending that number ([0010](0010-lock-modes-retention-and-compliance-floors.md)).
- **Conditional writes** (`If-None-Match`, `If-Match`) are an S3 capability that the fence needs ([0008](0008-the-log.md)). **To verify:** one conditional put on a locked test bucket, before any build.

### How the indexer reads several archives

The indexer needs a read credential on each project's bucket, limited to the `audit/` prefix and the checkpoints of its logs. Two rules shape the path:

- Pod code never calls the token service, so the indexer cannot chain roles.
- A workload reaches another account only through the target role of its pod identity association. A bucket policy that names the indexer's role would bypass that rule.

What fits is to run the audit installation as the vendor and customer's own installation, in their own account:

- **A regulated customer.** The archives sit in the customer's environment account. One pod identity association of the audit installation targets a role in that account, scoped to the `audit/` prefix and the checkpoints of each project bucket.
- **Any other customer.** The archives sit in the shared environment account, so there is no cross-account read.
- **Open (question 2):** whether one role that lists each project bucket meets [0013](0013-access.md)'s "scoped to it".
- **Key-policy prerequisite, before any build.** Each read needs `Decrypt` on the bucket's encryption key, granted in that key's policy. Opening a record is a separate step, under the seal's `evidence` key.

### The writer's lease store

The proposal keeps the writer's lease in the product's additional database, which is PostgreSQL. **Today the writer cannot do that.** `audit-writer` takes `--lease-store dynamodb` (the driver linked in the process) or `--lease-store socket` (a store driver beside the process), and no other value ([writer/cmd/audit-writer/main.go](../../writer/cmd/audit-writer/main.go), [host.go](../../writer/cmd/audit-writer/host.go)). Only DynamoDB is linked.

What the lease needs from a store ([writer/internal/writerd/lease.go](../../writer/internal/writerd/lease.go)): `Capabilities` that declare strict durability (a lossy store is refused), a linearizable `Get`, a `Transact` whose condition is "absent" or "at this version" and that answers `aborted` when the condition fails, and a version that grows and is returned by the write, because the version is the lease's epoch.

What atoom's PostgreSQL store driver offers (read at atoom commit 91ccba3, on 2026-12-12), in `store/postgres/service.go`:

| Need | The driver |
|---|---|
| Strict durability | declared in `Capabilities` (lines 34-36) |
| Linearizable `Get` | served on the primary, refused on a standby (lines 94-96) |
| Condition "absent" or "at this version" | checked inside `Transact` (lines 266-272), `aborted/version` when it fails (line 272) |
| Version that never goes back | a put raises the version by one, and continues it over an expired row not yet swept (lines 296-300) |

So the operations exist in atoom. Two things are not shown: no test in this repository runs the lease against that driver, and the strict claim holds across a failover only if the PostgreSQL cluster has a synchronous standby, which is the deployment's part (atoom's README for the driver says so).

**Prerequisite.**

| | |
|---|---|
| What | A PostgreSQL lease store for the writer, built on atoom's `store/postgres`. The first way needs no writer change: run the driver's thin main (`serve --socket`) beside the writer and give `--lease-store socket`. The second way is a new value of `--lease-store` that links the driver in the process, which is a change in the writer. **To verify:** which of the two the code supports end to end (the socket guard admits only the driver's own uid unless `--allow-uid` names the writer's, and no test covers it). |
| Who | The maintainers of the quota and writer work, in this repository's writer. Atoom's maintainers too, if a test of the lease finds that `store/postgres` lacks an operation. None is known to be missing today. |
| When | Before the first writer switch-on that keeps its lease in a product's additional database. Until then the writer keeps the DynamoDB lease where it runs today. |

The indexer must also `Open` records under each tenant's `evidence` key. Today `audit-seal` is a host for each project, with its own store of wraps and its own token audience, `audit-seal.<project>` ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). The role `indexer` exists in code and is refused until the indexer moves here ([seal/](../../seal/README.md)). [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md) says a seal role must never be given another project's table. **Decided (section 9, question 3):** the indexer calls each project's seal host with the `indexer` role and that project's audience, so no seal role holds another project's table. The reader opens records at query time the same way. Both roles are refused in code until they are built.

## 5. Retention for each customer

Two clocks run, and they are different things.

| | Archive | Index |
|---|---|---|
| What it is | the evidence | derived, structured fields; no record content |
| Retention set by | `AuditLog` for each log, in days, with no default ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | follows the archive: rows of records past the log's retention go when the log's objects do ([0012](0012-search-and-the-reader-api.md)) |
| Can be shortened | never, once locked in compliance mode | yes, and a rebuild restores what is still in the archive |
| Differs for each customer | yes, one `AuditLog` for each project of the pair | yes, because the index is the pair's own |

What deletion means for an index you can rebuild:

- **A row that is deleted comes back at the next rebuild** unless the rebuild is told to skip it. So a deletion that must last needs a rule the rebuild reads, not only a `DELETE`. [0012](0012-search-and-the-reader-api.md) says a tenant's exit purges its rows and that every later rebuild skips them. **To verify:** how the skip is kept. The repo describes the rule and shows no code.
- **At the end of the evidence retention** the `seal` block deletes the tenant's `evidence` wrap, and nothing can open the records again ([0011](0011-evidence-encryption-and-pseudonyms.md)). A rebuild then finds entries that do not open, and the `unreadable` path skips them ([rebuild the index](../runbooks/rebuild-the-index.md)). The rows should go at the same moment, so no readable copy outlives the key.
- **A legal hold is placed on the archive**, with the store's means ([legal hold](../runbooks/legal-hold.md)). The index does not hold anything the archive does not. Open question 5 asks whether the index may be shorter than the archive.
- **A customer that leaves** takes its audit installation with it: the database is dropped, and the archive follows the exit rule of [0011](0011-evidence-encryption-and-pseudonyms.md). With one installation for each customer, this is one decommission and not a purge from a shared index.

## 6. Reindex and drills

`audit reindex` is **planned and not built**. [Audit verify](../reference/audit-verify.md) lists it, and the [runbook](../runbooks/rebuild-the-index.md) says that until it exists, an indexer start with cleared cursors is the way. The design:

- `audit reindex --partition PROJECT/KIND [--from-size N]` builds a new generation beside the serving one, then the reader switches to it atomically. A failed rebuild leaves the old index serving ([0012](0012-search-and-the-reader-api.md)).
- A rebuild of the whole installation reads every `audit` log of the pair from its first checkpoint, from the archives alone.
- It is safe at any time, over a range already indexed, because indexing is keyed by the record's hash.
- It needs about twice the index's storage while two generations exist ([0012](0012-search-and-the-reader-api.md), consequences).

When to run it: after a restore, a schema or tokenizer change, a catalogue change that marks a new field, a tenant's exit, and on demand.

**Drills.** An index nobody has rebuilt is an index nobody knows how to rebuild. The proposal:

| Drill | What it proves | How often |
|---|---|---|
| Full rebuild into a scratch database | the archives are readable, the indexer's roles work, and the result has the same counts as following the log | a number to choose (open question 8) |
| One-project partition rebuild | the `--partition` path and the switch | with each release that changes the indexer |
| Cold start of the installation from nothing | the whole path: roles, the target role of the read path, the key policy, the `Open` grant, the cursors | when the installation is first built, and when a read role changes |

Each drill records the time taken. **No rebuild time is measured today.** The design volume is about 75,000 records a week for a project ([0008](0008-the-log.md)), so a first estimate is cheap, but it is a figure to measure with the real archives, with its date.

## 7. Failure modes

| Failure | What the user sees | What the design does |
|---|---|---|
| **The indexer lags** (slow, stopped, or the database is slow) | search misses the newest records | `audit.index.lag` and `audit.index.deferred` ([telemetry](../reference/telemetry-and-alerts.md)) alert. The reader's `Health` call shows the lag of each project. The writers and the archives are not affected. |
| **An archive the indexer cannot read** (the target role is changed, the key policy lacks `Decrypt`, the bucket policy is wrong, the account is closed) | one project goes stale; others do not | The indexer keeps one cursor for each log, so one unreadable log must not stall the rest. **To verify:** that the first indexer behaves so; this repo has no indexer code. The log's cursor stays where it was, the reason is `retry`, and the next pass resumes after the cause is fixed. The reader must say which projects are stale, so a person is not told "no results" when the truth is "not indexed". |
| **A checkpoint that does not verify** (bad signature or inconsistency) | one log stops | This is not lag. The indexer stops that log and raises an alarm that is not a lag alarm. The next step is `audit verify` and [the runbook](../runbooks/investigate-a-failed-verification.md). |
| **The `Open` grant is gone** (a seal host is down, or the indexer's or reader's role is refused) | rows stop arriving, and a record cannot be shown | The same `retry` path. The seal host's availability becomes a dependency of search, not of writing. |
| **An entry that does not open or decode** | none; it is skipped | `unreadable`: skipped and counted, because it will not read later either. It is a finding ([rebuild the index](../runbooks/rebuild-the-index.md)). |
| **The index database is lost or damaged** | search is down | Rebuild from the archives (section 6). No evidence is lost. |
| **The index database is altered by someone with access** | wrong search results | The record is read from the archive with its proof (`Get`), so an investigator who opens a record sees the truth. A forged row that points at no record shows as a missing proof. The installation's own operators are the people to restrict. |
| **A schema change** | none, if done by generation | A new generation is built beside the serving one, then switched ([0012](0012-search-and-the-reader-api.md)). The migration role owns the tables. |

## 8. Migration

**What the repo shows.** This repository holds no indexer and no index. The first indexer and reader are inside the identity product, with one index for each scope ([0012](0012-search-and-the-reader-api.md), [plan](../plan.md) step 3). So today's index is one for each scope, partitioned by project and log kind, beside that product.

**What changes for the data: nothing moves.** The index is derived, so migration is a rebuild in a new place, not a copy:

1. Build the audit installation for one pair: the namespace, the database, the indexer, the pod identity association and its target role, the `Decrypt` grant in the bucket keys' policy, the `Open` grant.
2. Start the indexer with no cursors. It reads every `audit` log of the pair from the first checkpoint.
3. Compare with the old index: the count of records for each project and log kind, and a sample of records by id. Compare each cursor with the log's newest checkpoint size.
4. Point the front and the console at the new reader. The old reader keeps serving until then.
5. Stop the old indexer and drop the old index after a period the maintainer chooses.

**The one thing that is not a rebuild: splitting a mixed index.** If today's scope holds several customers (one index with the tenants of several customers), the new installations split it by customer. That needs a map from tenant to customer. **To verify:** how many scopes exist today, and whether any holds more than one customer. Question 1 is decided; the map from tenant to customer is open question 12.

**Order.** One pair first, a pair whose archives are in the shared environment account, so that the read path is proved with no cross-account read before a regulated customer's account joins it.

## 9. Decided and open questions

**Prerequisites before any build** (not questions; each is stated where it arises):

- The PostgreSQL lease store for the writer (section 4).
- `Decrypt` on each bucket's encryption key, in that key's policy (section 4).
- One conditional put proved on a locked test bucket (section 4).
- Closed issuance of client certificates in the audit namespace (section 3).

### Decided

2026-12-12, maintainer decision. The numbers of the questions are kept, so that references hold.

| Question | Decision |
|---|---|
| 1. Is one vendor and customer pair exactly one scope? | **One pair is one scope.** The model of [0003](0003-the-neutral-model.md) holds without change. |
| 3. How does one indexer `Open` the records of many projects? | **Through each project's seal host**, with the `indexer` role and that project's audience. No seal role holds another project's table ([0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). The second check on `Open` ([0013](0013-access.md), open) is still to be decided with the grant. |
| 4. How are two products' pseudonyms of one person joined? | **On demand in the reader, per investigation, and the join is logged.** The labels stay each product's ([0018](0018-the-pseudonym-domain-label-is-the-products.md)). Who may ask for a join is to verify against [0011](0011-evidence-encryption-and-pseudonyms.md). |
| 10. May a regulated customer's opened content sit in the shared index? | **No opened content rests in the index.** It holds only sealed or pseudonymous structured fields (the actor's pseudonym, the action, the time, the object). A record is opened at query time through the seal. This replaces the option first written for this question, a separate installation in the customer's own account. |

### Open

Each question has options. The maintainer decides ([AGENTS.md](../../AGENTS.md)); a recommendation is marked as such.

**2. How is the read path scoped?** The path is settled (section 4): one pod identity association whose target role is in the account that holds the archives. What is open is the scope of that role.

| Option | Pros | Cons |
|---|---|---|
| A. One target role that lists each project bucket's `audit/` prefix and checkpoints | One association and one role to review. No cross-account read for a non-regulated customer. | The credential reaches every project of the pair. It needs a decision that this meets [0013](0013-access.md)'s "scoped to it". |
| B. One target role for each project, and one association for each | Each credential is scoped to one bucket, as [0013](0013-access.md) reads. A revoked role stops one project. | Several associations of one workload, and one role to create for each project. |

Not options, and why: a role chain from pod code (pod code never calls the token service), and a bucket policy naming the indexer's role (it bypasses the target-role rule). A replica of each archive in the installation's own bucket is also refused: it is a second copy of the evidence, with its own lock, as [0010](0010-lock-modes-retention-and-compliance-floors.md) refused for profiles.

**5. May the index retention be shorter than the archive's?**

| Option | Result |
|---|---|
| A. Equal (proposed) | Simple. The index holds what the archive holds. |
| B. A shorter window, older records through `audit search` or a partition rebuild on demand | Fewer rows kept. Slower old searches. |

**6. Where does the writer's lease live?**

| Option | Result |
|---|---|
| A. In the product's additional database (proposed for now) | The audit installation holds no product state. It needs the PostgreSQL lease store of section 4, a prerequisite that is not built. Until it is, the writer keeps its DynamoDB lease. |
| B. In the audit installation | The product holds nothing of audit. The writer then needs a network path and a credential into another installation, which makes the write path depend on it. |

**7. Where are the audit installation's own read records written?** Every read is audited ([0013](0013-access.md)). The reader of the audit installation is not a product. Options: it is a project of the pair with its own writer and archive (recommended: the same rules, no new path); or its records go to the vendor's own project.

**8. How often do drills run, and who runs them?** Options: each release; each quarter; on a change of the read path. The owner of the drill is a person of the audit installation, not of a product.

**9. How does a product that serves several customers pick the project?** An emitter is configured by its process ([0002](0002-pieces-and-holders.md)). A product that serves two customers in one process needs one stream and one project for each pair. Options: one emitter instance for each pair, chosen by the customer of the operation (recommended); one deployment of the product for each pair.

**11. How do staff-realm groups and customer-auditor roles map to the bindings?** Also, what is the customer-auditor path for a customer that has no staff realm? Options: no customer-auditor path (the vendor's staff read for them); a realm that the vendor runs for such customers; an export under the vendor's staff, audited.

**12. How does a customer map to tenants?** The usage record names the customer and the product ([0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md)), but the security record's tenant is the key's owner ([0003](0003-the-neutral-model.md)). The mapping is not written down. Options: one customer is one tenant; a customer has several tenants, mapped by a list in the scope's configuration; the customer is the scope itself and the tenants are its organisations.

## 10. Not in scope

- **A build.** No code, no chart, no `audit reindex`, no `postgres` driver. This note designs them.
- **The writer.** Its design, its lease, its seal and its archive do not change here.
- **The front, the console page and `audit verify`** ([0014](0014-the-front-the-console-page-and-audit-verify.md)). They are used as designed. Which executable the front is stays open there.
- **The usage log.** It has no index, and this note does not give it one ([0012](0012-search-and-the-reader-api.md)).
- **A Cedar schema and the first policy bundle** ([0013](0013-access.md)). This note names the bindings it needs and not the policy text.
- **The cost and the sizing** of the database and the cluster. They are the installation's, and no figure here is measured.
- **Prices, plans and balances.** audit holds none.
- **How an identity provider or a session service is built.** Section 3 states what search needs from them.

## Consequences

- A new customer means a new audit installation, and each is its own place to operate. That is the price of the separation.
- The indexer holds a read credential on many archives and an `Open` right on many projects. It becomes the most sensitive piece of the installation, and its roles need their own tests with the other checks switched off ([0013](0013-access.md)).
- A product no longer needs a search database. It keeps its writer, its archive, and (for now) its lease. A lease in the product's additional database needs the PostgreSQL lease store of section 4 first. Until then the writer keeps its DynamoDB lease, and no switch-on may rely on the other.
- Search availability depends on the read path and the seal hosts of every project of the pair, but writing does not.
- **Word search over record content is not offered** (decision on question 10). A search finds records by action, time, actor pseudonym, object and ids, and the reader opens the records it returns. [0012](0012-search-and-the-reader-api.md)'s full-text table over searchable fields is not built in this shape, and a tokenizer or a newly searchable field no longer needs a rebuild.
- **Showing records costs a call to the seal host for each record** the reader opens, and a seal host that is down stops that view, not the index. The latency of a page of results is a figure to measure.
- **The index leaks less.** A copy of it holds structured metadata and pseudonyms, not record content, which is why it may run on the shared cluster. It still tells who did what and when.

## Roads not taken

See [section 1](#not-chosen) for the three installation shapes. In addition:

- **The writer indexes as it writes.** Refused already in [0002](0002-pieces-and-holders.md): the writer would hold the index credential and stall when the index fails.
- **Back up the index.** It is derived. A backup would be a second copy of the index data, and a rebuild is the tested path.
- **One database for every customer with row-level security as the only wall.** Row-level security is a second wall ([0012](0012-search-and-the-reader-api.md)), not the first. With one database for each customer, the first wall is the database itself.
