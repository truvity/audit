# 0047. The products of one scope share a seal host and a reader, and each keeps its own writer

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Partly supersedes [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md): the audience of a project (C1), one writer for each seal host (C3), and a seal Deployment for each project (C4 and the chart). Partly supersedes [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md): the log key and the store of wraps of each project, and the installation's name. Partly supersedes [0037](0037-one-shared-audit-installation-for-each-vendor-and-customer.md): question 3, opening through each project's seal host. Partly supersedes [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md): the audience of a project, and exactly one writer. Built in part: the seal host's rules are built; `Open` for the reader, the chart and the measurement of the limits are not (see [Built and planned](#built-and-planned)).

## The words

A **scope** is the unit of keys and policy ([0003](0003-the-neutral-model.md)). One scope is one vendor and one **client company**, the company that an installation is made for. [0037](0037-one-shared-audit-installation-for-each-vendor-and-customer.md) calls that company the "customer". This record does not, because the field `customer_id` of a usage event means something else: whoever pays a product for its use ([0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md)). An installation serves one client company, and its logs may name thousands of customers.

An **installation** is one scope in one environment: its seal host, its reader, and the writers of its projects. It is what `audit-seal --installation` names.

## Context

- **Today a seal host serves one project.** Five products of one client company need five seal hosts of two pods each, five sets of data keys, five backups of the wraps and five restores to try ([0045](0045-every-data-key-has-a-recovery-key.md)).
- **The walls between them are thinner than they look.** The seal hosts of an environment share one wrapping key already, so only the grants on the stores of wraps keep the projects apart (0032). And the reader of the scope may open the records of all its projects in any case (0037).
- **The name of the installation is bound into every data key.** A seal host with another name cannot open what was sealed before. So this choice is made before the first production record, or it costs a second set of keys for as long as the logs are kept.

## Decision

**One installation for each scope and environment. Its products share the seal host and the reader. Each project keeps its own writer, its own bucket and its own cloud role.**

| Part | One for each |
|---|---|
| Seal host, two replicas behind one Service | installation |
| Data keys, the store of the wraps, the log key | installation |
| Reader | installation |
| Writer, its lease, stream, bucket and cloud role | project |

- **The installation's name** says the environment and the scope, such as `prod-example`. It is written like a project's name, because it is also in the audience of the tokens, `audit-seal.<installation>`. It never changes after the first production record.
- **The wrapping key** may still be shared by the installations of one environment (0032). Each installation has its own store of wraps, and no seal role may read the store of another. Decided (the owner, 2027-01-01): each environment has one P-384 wrapping key now, and a later move to a wrapping key for each client company stays possible.

### A caller acts for its own project

The keys no longer separate the projects of an installation, so the rules of the seal host do. Its reviewed configuration gives each caller a role **and a project**, and every call is checked against both.

| Call | Allowed only when |
|---|---|
| `Seal`, by a writer | the address names the installation's scope, the tenant whose key is used, and the writer's project |
| `Sign`, by a writer | the first line of the text is the origin of a log of the installation's scope and the writer's project |
| `Mac`, by an emitter | the domain label is the one declared for the emitter's project |
| `Open`, by the reader | as for `Seal`, with the project of the record it asks for. Planned with the reader |

- **A project has at most one writer identity,** and a seal host has at least one writer.
- **One log key is enough.** The origin that is signed names the project, and a verifier checks the origin. So a checkpoint of one project never passes for one of another.
- **The label of a project's pseudonyms is declared at the seal host.** The product still chooses it ([0018](0018-the-pseudonym-domain-label-is-the-products.md)). Two projects never share one.

### A broken product does not stop the others

- **Each caller has a limit of calls in a second.** One a little above it waits, one far above it is refused with `resource_exhausted`, reason `calls`. The writer tries again, as for any failed call.
- **Each caller has a limit of new data keys in an hour.** Without it a broken writer could fill the store of wraps with keys for tenants that do not exist. A call that needs one more key is refused, and calls for the keys that exist go on.
- Both are counted in each process. The defaults, 1000 and 1000, are guesses until the first deployment has been measured.

Note (2027-01-01): "calls for the keys that exist go on" is about calls, not about a writer's batch. The writer acknowledges a batch as a whole. When one batch asks for more new tenants' keys than the writer's share allows, the whole batch is delivered again until the share has refilled enough, and the records under keys that exist wait with it. Only the parts of a large batch that were stored before the refusal stay stored, and come again as repeats. The keys made before the refusal stay, so each delivery gets further. [Writer or witness outage](../runbooks/writer-or-witness-outage.md#2-restore-the-part) says what an operator does.

### What stays

- The writer cannot open anything, and no caller may erase, rotate or wrap keys again.
- The addresses, the envelopes, the origins and the log do not change.
- The socket on a board, with the peer's uid as the identity. Its callers name a project too.
- Two seal replicas, a certificate, the token on every call, and the refusals at the start of 0031 and 0038.
- Each project's bucket has its own role for the reader (0037, question 2).

### Built and planned

Built with this record: the roles with a project, the checks of `Seal`, `Sign` and `Mac`, both limits, the audience and the name. Planned: `Open` for the reader, the chart, and the measurement of the limits.

## Consequences

- Five products need one seal host of two pods in place of five with ten pods.
- There is one set of data keys, one backup and one restore to try.
- **Somebody who takes over the seal host reaches every project of the scope,** and no longer one. The host is small, has no way in but the seal port, and holds no log. Other scopes are not reached through its store.
- **When the seal host is down, every writer of the scope waits,** and an emitter that must name a person fails. Hence the two replicas.
- **A writer that is taken over can still write false entries into the log of its own project.** It cannot sign or seal for another project, and it cannot read.
- **The network must let the namespaces of all projects of the scope reach one Service,** and no other.
- **It is a breaking change of the flags of `audit-seal`:** a caller names a project, and the scope is required. A log that was written under the old name of an installation opens only through a seal host with that name.

## Roads not taken

- **A seal host for each project,** as today. A break-in reaches one project, for five times the keys, backups, restores and pods.
- **One writer for the whole scope too.** The fewest pods, but the writer would need the rights of every project's stream and bucket, and one broken message could hold up every log.
- **One installation for each vendor, or for all.** It mixes client companies in one set of keys. A company that leaves could not take its keys along, and could not be erased as a whole.
- **A log key for each project in the shared seal host.** One more key for each product, for a separation that the origin already gives.
- **The project taken from the caller's namespace.** It ties the name of a project to the cluster's layout, and a rename of a namespace would change what a caller may sign.
