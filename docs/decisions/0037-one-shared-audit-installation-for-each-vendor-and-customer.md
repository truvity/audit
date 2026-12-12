# 0037. One shared audit installation for each vendor and customer

Status: proposed, 2026-12-12 (the maintainer's direction; a design note and a draft, with no build yet; four questions are decided and nine are open, in section 9). When it is accepted it partly supersedes [0002](0002-pieces-and-holders.md) and [0012](0012-search-and-the-reader-api.md), and their Status lines change then. They are not edited now.

## 1. Context and decision

### Context

Each emitting product has its own writer, and the writer seals records into a write-once archive ([0002](0002-pieces-and-holders.md), [0008](0008-the-log.md)). That part works and does not change.

People need to search those archives, and search needs an index ([0012](0012-search-and-the-reader-api.md)). The design says **one index per scope, partitioned by project and log kind**, with one indexer per scope. It does not say where the index runs or who operates it. The first indexer and reader are built inside the identity product, a neighbour and not a piece of this repository ([plan](../plan.md), step 3). So the index sits beside one product, and the people who run that product can reach it.

Three needs push against that:

- An investigator must be able to trust what the index shows. The people who operate the audited product must not be able to change it.
- A person acts in several products. An investigation needs one timeline of that person, not one search per product.
- A customer has its own rules for where its records live and how long they stay. One customer's rules must not apply to another.

### Decision (proposed)

- **Each emitting project keeps its own writer.** It seals and writes to its own write-once archive. The bucket, the log keys, the stream and the fence are as in [0002](0002-pieces-and-holders.md) and [0008](0008-the-log.md).
- **One shared audit installation for each vendor and customer.** It holds an indexer that reads the archives of that pair's projects, a PostgreSQL index, and a search API.
- **The index is rebuilt from the archives by `audit reindex`.** It is not backed up ([0012](0012-search-and-the-reader-api.md)). A backup would be a second copy of index data, and a rebuild is the path that gets tested.
- **A product holds no audit index.** The writer's lease stays in the product's additional database, as the platform's earlier product-database shape gives each product one for its counters and the lease. That needs a lease store that does not exist yet (section 4, a prerequisite).

In this note an **audit installation** is the indexer, the index database, the reader and the front of one scope. It is not the `--installation` flag of `audit-seal`, which names a project inside an environment ([0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)).

[0003](0003-the-neutral-model.md) defines the **scope** as the unit of keys and policy, with one audit for each scope and a project for each product that emits in it. **One vendor and customer pair is one scope** (decided, question 1), so the model needs no change. What is new is where the scope's search runs and who may operate it.

### Why

| Reason | How the design gives it |
|---|---|
| Independence from the audited product | The index and the search API run in an installation that no product operator administers, and the product has no credential on them. The index is never evidence: a record is read from the archive with its inclusion proof (`Get`, [0012](0012-search-and-the-reader-api.md)), so a changed index row does not change what the archive holds. How far this separates people depends on who administers the shared cluster (section 4). |
| One timeline of a person across products | One index holds the projects of the pair, so one query spans them. A pseudonym is made under the tenant's `pseudonym` key, but its input starts with a label that each product sets ([0011](0011-evidence-encryption-and-pseudonyms.md), [0018](0018-the-pseudonym-domain-label-is-the-products.md)), so two products give different pseudonyms for one person. The reader joins them on demand (section 3). |
| Separation, residency and retention for each customer | One customer has its own archives, index database, keys and retention. The index holds no record content; the actor is a pseudonym; the other columns are structured fields the catalogue declares indexable. So it may run on the shared cluster (decided, question 10). |

### Not chosen

| Road | Why not |
|---|---|
| An index inside each product | The product's operators administer it, there is no single timeline of a person, and every product repeats the indexer and the database. |
| One installation for each vendor | It mixes customers in one index and one set of keys, so separation would rest on row filters alone. |
| One installation for the whole group | The same for every vendor and customer, and the road [0002](0002-pieces-and-holders.md) refused as "one audit for a whole installation". |
| The writer indexes as it writes | Refused in [0002](0002-pieces-and-holders.md): the writer would hold the index credential and stall when the index fails. |
| One database for every customer, with row-level security as the only wall | Row-level security is a second wall ([0012](0012-search-and-the-reader-api.md)). With a database for each customer the first wall is the database itself. |

## 2. Components and data flow

```mermaid
flowchart LR
    subgraph P1["Project A (per product, per vendor and customer)"]
        E1[Emitter in the product] --> S1[Project stream]
        S1 --> W1[Writer]
        W1 --> A1[(Archive A, write-once)]
        SH1[Seal host A]
    end
    subgraph P2["Project B"]
        E2[Emitter in the product] --> S2[Project stream]
        S2 --> W2[Writer]
        W2 --> A2[(Archive B, write-once)]
        SH2[Seal host B]
    end
    subgraph AI["Audit installation (one per vendor and customer)"]
        IX[Indexer] --> DB[(Index database, PostgreSQL)]
        DB --> RD[Reader: search API]
        RD --> FR[Front]
    end
    A1 -- read: target role, audit/ prefix --> IX
    A2 -- read: target role, audit/ prefix --> IX
    IX -. Open at index time .-> SH1
    IX -. Open at index time .-> SH2
    RD -. Open at query time .-> SH1
    RD -. Open at query time .-> SH2
    FR --> VS[Vendor staff]
    FR --> CA[Customer auditors]
```

| Piece | Runs in | Holds | Built today |
|---|---|---|---|
| Emitter | the product's process | nothing of audit's | yes, Go and Rust ([emitter/](../../emitter/README.md)) |
| Project stream | the product's platform | messages until the writer acknowledges | transports are atoom's |
| Writer and its seal host | the product's side, one pair for each project | the write credential; the keys | code in [writer/](../../writer/README.md) and [seal/](../../seal/README.md); the writer that runs is still the identity product's |
| Archive | one bucket for each project | the write-once log, `audit/` and `usage/` prefixes | the layout ([log layout](../reference/log-layout.md)) |
| Indexer | the audit installation | a read credential on each archive, the index's write credential, `Open` under `evidence` | not in this repository |
| Index database | the audit installation | no record content; the actor is a pseudonym; the other columns are structured fields the catalogue declares indexable | the SQLite driver is atoom's; `postgres` is planned |
| Reader (search API) | the audit installation | a read-only credential on the index and the archives; `Open` under `evidence` at query time | not in this repository |
| Front | the audit installation | nothing; it parses internet input | not built ([0014](0014-the-front-the-console-page-and-audit-verify.md)) |

What the records fix today ([0012](0012-search-and-the-reader-api.md)):

- The indexer follows each log by checkpoint, checks each checkpoint's signature and its consistency with the previous one, and reads entries up to the checkpoint's size. It indexes only the `audit` log. The `usage` log and the `billing/` prefix have no index.
- The index lags the log by a few seconds: the seal interval plus the indexer's pass.
- One indexer runs for each scope and takes no lease. Indexing is idempotent by the record's hash.
- The writer needs nothing from the index.

## 3. Identity and access to search

The audit installation's front and reader are the only way to search. The reader decides every call with Cedar and applies the result as a mandatory filter ([0013](0013-access.md)). The bindings of 0013 are the team and the auditor of a project, and the scope auditor.

| Who | Signs in through | Gated by | Status |
|---|---|---|---|
| The vendor's staff | a staff realm for customer data, with the platform's session service in front | a realm group or role, mapped to the scope auditor binding of this pair | The path is settled: the search shows customer data. **Open:** the mapping of a group or role to the binding. |
| The customer's own auditors | the customer's staff realm, in the customer's own identity installation | a realm role, mapped to the auditor binding and to the customer's own tenant | Only a regulated customer has such a realm. **Open:** the mapping, and a path for any other customer (question 11). A session site may have more than one issuer client and its own policy bundle, so a second token source fits. |
| A product's services | nothing | no binding | By design no product service reads the index. The principal types of the Cedar schema are not written ([0013](0013-access.md), open). |

- **Audience.** A token whose audience is not the front's registered client is refused, and a token for one scope's audit cannot be used for another's ([0013](0013-access.md)). **Open:** the audience and client names and who registers them. It is one audience for the audit search, apart from any product's, because a token carries one audience.
- **Tenant.** A tenant reads its own records, under grants for its own tenant ([0013](0013-access.md)).
- **No product credential on the index.** Row-level security and the stores' own control are the checks of 0013. The database accepts only the indexer, the reader and the migration role, by certificate ([0012](0012-search-and-the-reader-api.md)), and a network policy admits only those pods. **To verify:** who can issue client certificates in the audit namespace. A namespace can issue from its own issuer today, and the database-role guard only reports, so the claim holds only if issuance is closed.

### How a search runs

The reader decides the grant, filters the index on the columns of section 4, and returns rows that name their log entry. It opens a record only to show it (the `full` view, `Get`, an export), through the project's seal host, and `Get` returns the canonical bytes with their inclusion proof ([0012](0012-search-and-the-reader-api.md)). **Word search over record content is not offered.** Every read is audited with the rule that granted it ([0013](0013-access.md)); where that record goes is question 7.

### The reader's Open at query time

The seal host does not check the user's grant. Under [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) it authenticates the caller's workload by a projected token with the audience `audit-seal.<project>`, maps the identity to a role (`--caller`), and the role's rules decide the call ([seal/](../../seal/README.md)). So:

- **The reader's seal role** is the `reader` role of [0011](0011-evidence-encryption-and-pseudonyms.md): `Open` under `evidence`. It is named in the code and refused every call until it is built (the roles at [seal/seal.go](../../seal/seal.go) lines 64-68, and the `Decide` comment at lines 326-329). One identity has one role, so the reader and the indexer are two identities.
- **What the seal host receives** is the role and audience of the caller and the call, which carries the entry's address (the bound data is the scope, tenant, project, log and record id, [0011](0011-evidence-encryption-and-pseudonyms.md), "Evidence encryption"). It never sees the user or the grant. The seal host's log does not make a read record: `observe` logs every event with the caller, the operation and the purpose, and leaves the scope and the tenant out on purpose ([main.go](../../seal/cmd/audit-seal/main.go), lines 554-572), and [seal/README.md](../../seal/README.md) (line 87) mentions only refusals. So the audited read record has to come from the reader (question 7).
- **So the grant is checked once, in the reader.** A compromised reader that asks for the right tenant can open that tenant's records in every project of the pair, and the seal host cannot tell it from a true call. That is the second check that [0013](0013-access.md) leaves open. It is a **prerequisite**: before any build, decide how a grant that the Cedar decision made reaches the seal host (a signed grant that names the tenant, or another way).

### Joining a person across products

The join is a **named-subject reversal under [0011](0011-evidence-encryption-and-pseudonyms.md)** ("Pseudonyms"):

- Only the tenant's own audit role, whose grant carries the tenant's declared reversal permission, may ask. The reader answers for a subject that the asker names, and the operator of the installation cannot. Who holds the permission when vendor staff investigate is question 14.
- It is bounded for each epoch (a UTC month): the reader answers for a range of epochs, and a pseudonym of one product and one month.
- It is logged under the asker's name.
- **Which key applies.** A pseudonym is made under the tenant's `pseudonym` key, so a pair with several tenants has several keys, and a join is made for one tenant at a time. A pair with one tenant needs one key. This depends on question 12.
- The log of a join is a read record, so it lands where question 7 puts the installation's read records. This note keeps the recommendation there and does not decide it.

## 4. Where it runs and stores

### Where the pods run, and who administers them

- **The indexer, reader, front and index database run on the platform's shared cluster**, in its single region, in a namespace of their own for each pair. The decision on question 10 is about the index, which holds no record content. For a regulated customer the account of the archives is the customer's and the pods are not (see the read path). Question 13 asks whether that is enough.
- **Who administers the shared cluster** is not shown in the records. **To verify:** whether those people overlap with the operators of the products. If they do, the independence of section 1 rests on the database roles, the network policy and the proof of `Get`, not on separate people.
- **The seal host is on the product's side** (record 0031: a Deployment for each project). Product operators can stop it or refuse `Open`, which stops search from showing records. The index rows stay, so a hit that cannot be opened is visible, and a rise of refusals is an alarm (section 7).

### The index database

- A PostgreSQL in the `cnpg` mode of [0012](0012-search-and-the-reader-api.md) (the record also offers `rds`, `aurora` and `external`), one database for one pair, with an indexer role that writes, a reader role that reads, and a migration role that owns the tables.
- **Not backed up.** The cost of losing it is the time of a rebuild (section 6).
- **What the index holds:** no record content; the actor is a pseudonym; the other columns are structured fields the catalogue declares indexable.

| Column | Content |
|---|---|
| Time, recorded at | when the action happened, and the writer's stamp |
| Project, log kind, log, tenant | where the entry lives |
| Action, class, activity, outcome | what happened, and how it ended |
| Actor | the actor's pseudonym, never a name |
| Record id, trace id, request id | the joins to other records and to a trace |
| Entry position | the log and entry in the archive, so the reader can fetch and open it |

- **The object (target) identifier is not in the table.** The catalogue declares the target path ([action table and catalogue](../reference/action-table-and-catalogue.md)), but [0004](0004-the-record-format.md) and [0012](0012-search-and-the-reader-api.md) do not say that a target is never personal data, and 0012 lets a catalogue mark a personal field searchable. So the object is stored only where a catalogue declares its path indexable. **To verify:** that this declaration is a sufficient guard.
- There is **no copy of the record, no full-text table over content, and no attribute table of content fields.** This overtakes the parts of [0012](0012-search-and-the-reader-api.md) that store the record once and a full-text table.
- **The indexer opens each record once**, through the seal host. The clear envelope ([0011](0011-evidence-encryption-and-pseudonyms.md), "Evidence encryption") holds `metadata.uid`, `time`, `metadata.tenant_uid`, `class_uid`, `activity_id`, `status_id` and `actor.user.type_id`, plus the writer's stamps. So the id, time, tenant, class, activity, outcome and stamps need no `Open`. The envelope leaves out the action (`metadata.event_code`) on purpose, and it holds the actor's type, not a pseudonym. The trace and request ids are not in it either. **The action alone forces the `Open`**, and the actor pseudonym and the ids do too. The operator's view is "the class, the outcome and rotating pseudonyms" (0011, same section), but the envelope's list has no pseudonym field. **To verify:** whether those pseudonyms could fill the actor column; the action would still need the `Open`. The indexer keeps only the columns above.
- A pseudonym links one person's records within one month only ([0011](0011-evidence-encryption-and-pseudonyms.md)). A search across months or products goes through the join of section 3.

### The archives

An archive is a project's bucket. It belongs to one project and is written by that project's writer only ([0003](0003-the-neutral-model.md), [0010](0010-lock-modes-retention-and-compliance-floors.md)).

| Customer | The primary archive | The vault |
|---|---|---|
| A regulated customer | in that customer's own environment account, under Object Lock | the customer's vault account holds only a locked replica and backups. No writer or reader role works there, and workloads have no read path to it: only a break-glass restore. |
| Any other customer | in the shared environment account | not used |

- The indexer reads the primary archive and never the replica. A replica of each archive in the installation's own bucket is refused: it is a second copy of the evidence with its own lock, as [0010](0010-lock-modes-retention-and-compliance-floors.md) refused for profiles.
- **Lock mode.** Governance until the security policy sets a retention period, then compliance. **Compliance is audit's requirement**, pending that number ([0010](0010-lock-modes-retention-and-compliance-floors.md)).
- **Conditional writes** (`If-None-Match`, `If-Match`) are an S3 capability that the fence needs ([0008](0008-the-log.md)). **To verify:** one conditional put on a locked test bucket, before any build.

### The read path

The indexer needs a read credential on each project's bucket, limited to the `audit/` prefix and the checkpoints of its logs. Pod code never calls the token service, so it cannot chain roles. A workload reaches another account only through the target role of its pod identity association, so a bucket policy that names the indexer's role would bypass that rule.

- **A regulated customer.** The pods run on the shared cluster. One pod identity association targets a role in the customer's environment account, scoped to the `audit/` prefix and the checkpoints of each project bucket.
- **Any other customer.** The archives sit in the shared environment account, so there is no cross-account read.
- **Open (question 2):** whether one role that lists each project bucket meets [0013](0013-access.md)'s "scoped to it".
- **Key-policy prerequisite.** Each read needs `Decrypt` on the bucket's encryption key, granted in that key's policy. Opening a record is a separate step, under the seal's `evidence` key.

### The indexer and the reader open through each project's seal host

Decided (question 3). Each seal host has its own store of wraps and its own audience, `audit-seal.<project>`, and [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md) says no seal role may hold another project's table. So the indexer and the reader each call every project's seal host with their own role, and the network needs a path from the audit installation to each product's cluster. Both roles are refused in code until they are built.

### The writer's lease store

The writer's lease lives in the product's additional database, with the product's counters. This follows the platform's earlier product-database shape, where each product gets an additional database for counters and the lease; it is not a decision of this note. **Today the writer cannot do that.** `--lease-store` takes `dynamodb` (linked in the process) or `socket` (a store driver beside the process), and nothing else ([host.go](../../writer/cmd/audit-writer/host.go)). atoom's [store/postgres](https://github.com/truvity/atoom/tree/master/store/postgres) declares strict durability and offers a linearizable `Get`, conditions "absent" and "at this version", and growing versions, which are the operations the lease reads ([lease.go](../../writer/internal/writerd/lease.go)). Nothing here runs the lease against it, and its durability across a failover needs a synchronous standby, which is the deployment's.

**Prerequisite.** *What:* a PostgreSQL lease store for the writer, built on `store/postgres`, either through the socket driver (no writer change; **to verify** the socket guard's uid and a test) or linked in the process with a new `--lease-store` value. *Who:* the maintainers of the quota and writer work, in this repository's writer, and atoom's if a test finds an operation missing. *When:* before the first writer switch-on that keeps its lease in a product's additional database. Until then the writer keeps its DynamoDB lease where it runs today.

## 5. Retention for each customer

| | Archive | Index |
|---|---|---|
| What it is | the evidence | derived structured fields, no record content |
| Retention set by | `AuditLog` for each log, in days, with no default ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | open (question 5; the recommendation is the archive's) |
| Can be shortened | never, once locked in compliance mode | yes: a rebuild restores what the archive still holds |
| Differs for each customer | yes | yes, because the index is the pair's own |

What deletion means for an index you can rebuild:

- **A deleted row comes back at the next rebuild** unless the rebuild skips it. The rule is that a tenant's exit purges its rows and every later rebuild skips them ([0011](0011-evidence-encryption-and-pseudonyms.md), "A tenant's exit"; [0012](0012-search-and-the-reader-api.md)). Only the mechanism and the signal are open: how the skip is kept, and who purges.
- **When the evidence wrap is deleted**, the `seal` block deletes the wrap ([0011](0011-evidence-encryption-and-pseudonyms.md)) and nothing in the records touches the index. The proposal: the indexer is the only writer of the index, so it deletes the rows of that tenant, on a signal that the design must name. The signal is open. After that, a reindex cannot recreate the action and actor columns, because the entries no longer open and the `unreadable` path skips them. Columns that come from the clear envelope (time, tenant, class, outcome) could be recreated, so the rebuild must skip the tenant too.
- **A legal hold is placed on the archive**, with the store's means ([legal hold](../runbooks/legal-hold.md)). The index holds nothing the archive does not.
- **A customer that leaves** takes its audit installation with it: the database is dropped, and the archive follows the exit rule of [0011](0011-evidence-encryption-and-pseudonyms.md).

## 6. Reindex and drills

`audit reindex` is **planned and not built** ([audit verify](../reference/audit-verify.md)). Until it exists, an indexer start with cleared cursors is the way ([runbook](../runbooks/rebuild-the-index.md)). The design: `audit reindex --partition PROJECT/KIND [--from-size N]` builds a new generation beside the serving one, then the reader switches to it atomically, and a failed rebuild leaves the old one serving ([0012](0012-search-and-the-reader-api.md)). It is safe at any time, because indexing is keyed by the record's hash, and it needs about twice the index's storage while two generations exist. Run it after a restore, a schema change, a catalogue change that declares a new indexable field, a tenant's exit, and on demand.

**Drills.** Rebuild the whole installation into a scratch database, and compare the counts with the logs' checkpoint sizes; rebuild one project's partition and switch. Run both when the installation is first built and when the read path or a role changes; the cadence is question 8. No rebuild time is measured today. The design volume is about 75,000 records a week for a project ([0008](0008-the-log.md)), so a first estimate is cheap, but it needs the real archives and a date.

## 7. Failure modes

| Failure | What the user sees | What the design does |
|---|---|---|
| **The indexer lags** | search misses the newest records | `audit.index.lag` and `audit.index.deferred` alert ([telemetry](../reference/telemetry-and-alerts.md)). The reader's `Health` call shows the lag of each project. Writers and archives are not affected. |
| **An archive the indexer cannot read** (the target role changed, the key policy lacks `Decrypt`, the bucket policy is wrong, the account is closed) | one project goes stale | One cursor for each log, so one unreadable log must not stall the rest (**to verify**: this repository has no indexer). The cursor stays and the next pass resumes. The reader must say which projects are stale, so "no results" is not mistaken for "not indexed". |
| **A checkpoint that does not verify** (bad signature or a consistency failure) | one log stops | Not lag: the indexer stops that log and raises an alarm of its own. Next: `audit verify` and [the runbook](../runbooks/investigate-a-failed-verification.md). |
| **A checkpoint that shrinks** (size below the cursor) | one log stops | A rollback or a fork. Handled as a failed consistency check. |
| **A missing entry below a checkpoint's size** | one log stops at that entry | The log could not be read, so the cursor stays and the next pass resumes (`retry`, [rebuild the index](../runbooks/rebuild-the-index.md), line 28). `unreadable` is for an entry that was read and does not open or decode, which is skipped and is a finding (line 29). A signed checkpoint with a missing entry below it is also a failed verification, so it alarms. |
| **A skipped checkpoint** (the next checkpoint is far ahead) | none | Normal if the consistency proof from the cursor's checkpoint holds. A gap in the history under `checkpoints/<size>` is a verification finding ([0008](0008-the-log.md)). |
| **The writer's lease is lost** (the lease store is down, or a replica fails) | new records arrive later | The holder stops writing before the lease expires and a standby takes over after it ([writer state](../reference/writer-state.md)). Messages wait in the stream, so products are not blocked. The index is unaffected and shows only the delay, because no new checkpoint is written meanwhile. |
| **A seal host is down, or its operators refuse `Open`** | rows stop arriving; a hit cannot be shown | The same `retry` path. Rows already indexed stay visible, so a hit that cannot be opened is visible, and the refusals are an alarm. This is the product-side dependency of section 4. |
| **An entry that does not open or decode** | none; it is skipped | `unreadable`: skipped and counted. It is a finding ([rebuild the index](../runbooks/rebuild-the-index.md)). |
| **The index database is lost or damaged** | search is down | Rebuild from the archives. No evidence is lost. |
| **The index database is altered** | wrong search results | The record opened from the archive with its proof shows the truth. A forged row that names no entry shows as a missing proof. The installation's operators are the people to restrict. |
| **A schema change** | none, if done by generation | A new generation beside the serving one, then a switch ([0012](0012-search-and-the-reader-api.md)). |

## 8. Migration

This repository holds no indexer and no index, and today's index is one for each scope, beside the identity product ([0012](0012-search-and-the-reader-api.md), [plan](../plan.md) step 3). Nothing moves: the index is derived, so a new installation is built for one pair, reads the pair's archives from the first checkpoint, and is compared with the old index (counts for each project and log kind, a sample by id, each cursor against the log's newest checkpoint). The front and console then point at it, and the old index is dropped after a period the maintainer chooses. Start with a pair whose archives are in the shared environment account, so the read path is proved before a regulated customer's account joins. If today's scope holds several customers, the new installations split it by customer, which needs a map from tenant to customer (**to verify:** how many scopes exist today and whether any holds more than one customer; question 12).

## 9. Decided and open questions

**Prerequisites before any build** (not questions; each is stated where it arises): the PostgreSQL lease store for the writer (section 4); the grant that reaches the seal host, and the place of the read records (question 7), which both `Open` and the join depend on (section 3); `Decrypt` in each bucket key's policy and one conditional put on a locked test bucket (section 4); closed issuance of client certificates in the audit namespace (section 3).

### Decided

2026-12-12, maintainer decision. The numbers of the questions are kept, so that references hold. Question 6 (where the lease lives) is not a question any more: it is a prerequisite, above.

| Question | Decision |
|---|---|
| 1. Is one vendor and customer pair exactly one scope? | **One pair is one scope.** The model of [0003](0003-the-neutral-model.md) holds without change. |
| 3. How does one indexer `Open` the records of many projects? | **Through each project's seal host**, with the `indexer` role and that project's audience ([0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md): no seal role holds another project's table). The reader does the same with the `reader` role. |
| 4. How are two products' pseudonyms of one person joined? | **On demand in the reader, per investigation, and the join is logged.** It is a named-subject reversal under [0011](0011-evidence-encryption-and-pseudonyms.md) (section 3). The labels stay each product's. |
| 10. May a regulated customer's opened content sit in the shared index? | **No record content; the actor is a pseudonym; the other columns are structured fields the catalogue declares indexable.** A record is opened at query time through the seal. |

### Open

Each question has options. The maintainer decides ([AGENTS.md](../../AGENTS.md)); a recommendation is marked.

**2. How is the read path scoped?** The path is settled (section 4): one pod identity association whose target role is in the account that holds the archives. What is open is the scope of that role.

| Option | Pros | Cons |
|---|---|---|
| A. One target role that lists each project bucket's `audit/` prefix and checkpoints | One association and one role to review. | The credential reaches every project of the pair. It needs a decision that this meets [0013](0013-access.md)'s "scoped to it". |
| B. One target role for each project | Each credential is scoped to one bucket. A revoked role stops one project. | Several associations of one workload, and a role to create for each project. |

**5. May the index's retention be shorter than the archive's?** (A. Equal, recommended: simple, and the index holds what the archive holds. B. A shorter window, with older records through `audit search` or a partition rebuild on demand: fewer rows kept, slower old searches.)

**7. Where are the audit installation's own read records, and the join log, written?** Every read is audited ([0013](0013-access.md)), and the reader is not a product. Options: a project of the pair with its own writer and archive (recommended: the same rules, no new path); or a project of the vendor.

**8. How often do drills run, and who runs them?** Options: each release; each quarter; on a change of the read path. The owner is a person of the audit installation, not of a product.

**9. How does a product that serves several customers choose the project?** [0003](0003-the-neutral-model.md) gives a product that emits in two scopes a project in each. An emitter is a library configured by its process ([0002](0002-pieces-and-holders.md)), so one process may hold two emitter instances. Two points stay open: (a) how the operation's tenant picks the instance; (b) whether one process may hold an identity on two projects' streams, as [0002](0002-pieces-and-holders.md) lets only a project's own emitters publish to it and authenticates each emitter by its platform identity. Options: one instance for each pair, chosen by the customer of the operation, with one identity for each stream (recommended); one deployment of the product for each pair.

**11. What is the auditor path for a customer with no staff realm?** Options: none (the vendor's staff read for it); a realm that the vendor runs for such customers; an export under the vendor's staff, audited.

**12. Which tenants does a pair have?** The usage record names the customer and the product ([0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md)), but the security record's tenant is the key's owner ([0003](0003-the-neutral-model.md)). Options: one tenant for each pair; several tenants, listed in the scope's configuration. The answer sets how many pseudonym keys a join touches (section 3).

**13. For a regulated customer, is a target role in its account enough?** The index holds no content (question 10), but the reader and the indexer hold opened records in memory while they work. Options: a target role in the customer's account, with the pods on the shared cluster (simple); also the reader and indexer pods in the customer's environment account (opened content never leaves it; a cluster and a database to run there).

**14. Who holds the reversal permission when vendor staff investigate?** [0011](0011-evidence-encryption-and-pseudonyms.md) gives the permission to the tenant's own audit role and not to the operator. Options: the customer's audit role makes the join when vendor staff ask it to; the permission is granted to a named vendor role, which needs a change to 0011's rule; vendor staff get no cross-product join.

## 10. Not in scope

- A build: no code, chart, `audit reindex` or `postgres` index driver.
- The writer, its seal and its archive, which do not change here.
- The front, the console page and `audit verify` ([0014](0014-the-front-the-console-page-and-audit-verify.md)), used as designed, and the usage log, which has no index.
- A Cedar schema and the first policy bundle ([0013](0013-access.md)), and the cost and sizing of the database and cluster.

## Consequences

- A new customer means a new audit installation to operate. That is the price of the separation.
- **Word search over record content is not offered.** A search finds records by time, action, actor pseudonym and ids, and the reader opens what it returns. [0012](0012-search-and-the-reader-api.md)'s full-text table is not built in this shape.
- **The reader's exposure is larger.** It opens records at query time, so a compromised reader can open any tenant's records of any project of the pair until the grant reaches the seal host (section 3). The indexer holds a read credential on many archives and an `Open` right on many projects. Both need tests with the other checks switched off ([0013](0013-access.md)).
- **Showing records costs a seal-host call for each record**, and a seal host that is down stops that view and not the index. The latency of a page is a figure to measure.
- The index leaks less: no record content; the actor is a pseudonym; the other columns are structured fields the catalogue declares indexable. It still tells who did what and when.
- Search availability depends on the read path and the seal hosts of every project of the pair, but writing does not.
