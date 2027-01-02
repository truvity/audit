# Configuration kinds

This page lists the documents that configure audit, and every field of each.

The decision is in [0015](../decisions/0015-configuration-kinds.md), and the fields are in [0023](../decisions/0023-the-fields-of-the-configuration-kinds.md). audit declares five kinds to atoom's `state` registry. A document is reviewed in git before it is published, and a piece checks its form and its content before it uses it. The pieces write none of them.

The documents are plain and not signed. They are trusted by who may write their source and by review in git ([0041](../decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)).

Until a host runs atoom's `state` block, audit's pieces read the same documents through the source port ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7)).

**Released:** the five kinds as `audit.config.v1alpha1` (`config/proto/audit/config/v1alpha1/config.proto`), and their loader, the Go module `github.com/truvity/audit/config` ([config/](../../config/README.md)). **Planned:** the declaration of the kinds to atoom's `state` registry, the `table` of `AuditCatalogue`, and the configuration check of the floors, the bucket guard and the tiers ([0010](../decisions/0010-lock-modes-retention-and-compliance-floors.md), [0019](../decisions/0019-floors-are-a-declared-switch.md)).

## The document

- **A document is a plain document** ([0041](../decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)): one JSON object with three members, `kind`, `seq` and `payload`, and no other. For example `{"kind": "AuditLog", "seq": 3, "payload": {"default": { ... }}}`. The loader refuses a document whose `kind` is not the one it asked for, so a document put at the wrong name is never read as another kind; a `seq` that is not a positive integer below 2^53; a lower `seq` than the one in force; and the same `seq` with another payload. The `seq` guards against a stale copy or a cache that went back, whatever the source; it is not a substitute for the write permission.
- **Who may write it is the trust.** Nothing in a document is signed. The identity and access rules on its source (IAM or a workload identity on a store, file permissions on a directory), and the review of the change in git before it is published, decide who could have written it. `AuditLog` and `AuditErasure` are the kinds that only the owner may change: the write permission for them is held by the owner alone, and no delivery pipeline and no workload identity of a cluster holds it. A change of an `AuditErasure` has two approvals. Where else two people must agree, the change to the source is reviewed with two approvals. The installation's documentation says, for each kind, who holds the write permission; audit does not check it.
- **The payload is a JSON object that maps each item's id to the item.** The field names are snake_case, as below. A closed set of words is a string that holds the word. A member that is not a field of the kind is refused.
- **A document is read by the kebab-case name of its kind:** `audit-log`, `audit-catalogue`, `audit-witnesses`, `meter` and `audit-erasure`. The file driver reads `<name>.json`, and AppConfig reads the configuration profile of that name.
- **`audit-config render` checks a document before it is published.** It checks a payload by the loader's rules for its kind and, with `--out`, writes the plain document; with `--document` it checks a plain document; with `--previous` it checks that the document may follow the one it replaces ([the writer's page](../../writer/README.md#audit-config)).

## AuditLog

One document for each project, with one item, `default`.

| Field | Holds | Rule |
|---|---|---|
| `project` | The project | Must equal the writer's project. 1 to 64 letters, digits, `.`, `_` or `-`. |
| `scope` | The scope's name ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7)) | Must equal the writer's scope. The same form as `project`. |
| `bucket` | The project's blob destination | Required. See below. |
| `logs` | The logs of the project | At least one. Each `kind` and `id` once. See below. |
| `products` | Product names. The writer does not read them: it accepts only a `metadata.product.name` equal to `project`, and refuses any other ([0002](../decisions/0002-pieces-and-holders.md), [0047](../decisions/0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md)). | Exactly one, equal to `project`. Any other list is refused. |

`bucket`:

| Field | Holds | Rule |
|---|---|---|
| `driver` | The blob driver, such as `s3` or `fs` | A lower-case word |
| `name` | The bucket's name, as the driver knows it | |
| `lock_mode` | `none`, `removable` or `compliance` | Required. Set by the backend; a check by the writer against the bucket is planned ([0010](../decisions/0010-lock-modes-retention-and-compliance-floors.md)). |
| `bucket_guard` | `report` or `require` | `report` when absent ([0010](../decisions/0010-lock-modes-retention-and-compliance-floors.md)) |
| `breakglass_roles` | The roles that may still bypass governance retention, delete a version or change the lock | Each once |

A log, one entry of `logs`:

| Field | Holds | Rule |
|---|---|---|
| `kind` | `audit` or `usage` | |
| `id` | The log's id. Its prefix in the bucket is `<kind>/<id>/`. | The same form as `project` |
| `origin` | The origin line of its checkpoints, `<host>/<scope>/<project>/<kind>/<id>` ([0008](../decisions/0008-the-log.md)) | Every segment after the host must be those of this document |
| `retention_days` | The retention, in days | No default. A log whose `floors` is `enforce` must declare one ([0019](../decisions/0019-floors-are-a-declared-switch.md)). |
| `floors` | How the configuration check applies the floors to the log: `enforce` or `report` | `enforce` refuses, `report` warns; `enforce` when absent. The deployment sets it; no scope or installation name is a switch ([0019](../decisions/0019-floors-are-a-declared-switch.md)) |
| `tiers` | A list of `{after_days, storage_class}`: an age in days, at least 1, and a storage class in the driver's words | In increasing age. A tier the driver lacks is refused. A tier never touches retention. |
| `profiles` | The ids of the compliance profiles the log keeps | Each once. The strictest value of each floor applies. |

## AuditErasure

One document for each installation, with one item, `default` ([0048](../decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)). It lists the tenants that left and whose data keys are erased. The seal host reads it, and refuses every call under a listed key.

| Field | Holds | Rule |
|---|---|---|
| `scope` | The scope's name | Must equal the seal host's scope. The same form as `project` of `AuditLog`. |
| `tenants` | The erased tenants | Each `tenant` once. Empty while nobody has left. See below. |

An entry of `tenants`:

| Field | Holds | Rule |
|---|---|---|
| `tenant` | The tenant's id, as `metadata.tenant_uid` of its records | 1 to 128 lower-case letters, digits, `-`, `_` or `.`, and not `-`, `.` or `..` |
| `pseudonym` | The day on which it was decided to erase its `pseudonym` keys | Required. `YYYY-MM-DD` |
| `evidence` | The same for its `evidence` keys, when the evidence retention has ended | Optional. `YYYY-MM-DD` |

```json
{"kind": "AuditErasure", "seq": 2, "payload": {"default": {"scope": "example", "tenants": [{"tenant": "tenant-1", "pseudonym": "2027-02-01"}]}}}
```

- **A line holds from the moment the document is in force,** whatever day it names.
- **Lines are only added.** A document that lacks a tenant or a purpose of the one in force is refused. A day may be corrected. A host that starts holds no earlier document, so the review of a change compares the two with `audit-config render --previous`.
- **A wrong line destroys evidence:** new records of a tenant that is listed for `evidence` are refused, and their content is not kept.

## AuditWitnesses

One item for each log, whose id is `<kind>/<log id>` of a log of the project's `AuditLog`.

| Field | Holds | Rule |
|---|---|---|
| `witnesses` | Each witness: its `driver` (`none`, `peer`, `external`), its `verifier_key` and its `address` | The verifier key is C2SP signed-note verifier key text, `<name>+<hex key id>+<base64 key>`, each once. The address is an `http` or `https` URL. A `none` witness has neither. |
| `required` | The number of cosignatures a verifier requires | At most the number of witnesses that are not `none` |

## AuditCatalogue

One document for each project, with one item, `default` (a singleton).

| Field | Holds | Rule |
|---|---|---|
| `release` | The release the table came from. It decides nothing ([0043](../decisions/0043-the-writer-does-not-compare-releases.md)). | A semantic version without a `v` |
| `policy` | The version of the schema policy ([action table and catalogue](action-table-and-catalogue.md#the-catalogue)) | At least 1. A reader refuses a version it does not know. |
| `actions` | The action names, `metadata.event_code` of every record the project may emit | At least one, each once: two or more words joined by dots. A word starts with a lower-case letter and holds lower-case letters, digits, `_`, and single `-` inside it (never at its start or end), so `url-shortener.link.create` is an action. |
| `schemas` | The shared definitions, `defs.schema.json`, and `<action>.schema.json` for each action, each a `name` and its `json` | One for each action and the definitions, and nothing else. Each is a JSON object. Whether they compile is the writer's check. |
| `action_meters` | The meters each metered action may carry ([0028](../decisions/0028-the-catalogue-names-the-meters-of-each-action.md)): a list of `{action, meters}`, `meters` being the names of `Meter` items | Optional. Each `action` one of `actions` and listed once; at least one meter, each once. An action with no entry carries no usage. Whether a `Meter` document declares each meter is the writer's check of a message. |

**Planned:** `table`, the action table itself, when its generator is part of audit ([0023](../decisions/0023-the-fields-of-the-configuration-kinds.md)). The generator then writes `action_meters` from it.

## Meter

One item for each meter, whose id is its name.

| Field | Holds | Rule |
|---|---|---|
| `name` | The CloudEvents `type`. Fixed. | Equals the item's id. A lower-case letter, then at most 63 of `a-z`, `0-9`, `_`, `.` and `-` ([0049](../decisions/0049-the-names-in-a-usage-event-have-one-form.md)) |
| `unit` | Such as `requests` or `bytes`. Fixed. | A lower-case letter, then at most 31 of `a-z`, `0-9` and `_` |
| `kind` | `count` or `gauge`. Fixed. | |
| `combine` | For a gauge: `avg`, `max` or `last` | Required for a gauge, absent for a count |
| `outcomes` | The outcomes it records: `success`, `failure` | Each once. Absent means `success` alone. |
| `retired` | Whether it is retired | |

A meter is a fixed document: a change is a new meter.

The writer reads the `Meter` document with `AuditLog` and `AuditCatalogue`, and checks each usage event against it ([usage event](usage-event.md#what-the-writer-checks)). `audit-writer` requires it when the `AuditLog` declares a usage log, and starts without it otherwise; the loader takes it as an optional kind (`Options.Optional`), and a Meter document once in force is replaced, never withdrawn by its absence.
