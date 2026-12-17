# Configuration kinds

The decision is in [0015](../decisions/0015-configuration-kinds.md), and the fields are in [0023](../decisions/0023-the-fields-of-the-configuration-kinds.md). audit declares four kinds to atoom's `state` registry. A document is signed, reviewed and verified before a piece uses it. The pieces write none of them.

**Decided, not yet built:** [0041](../decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md) removes the signing. The documents will be plain, trusted by who may write their source and by review in git. The paragraphs below on the signed format and on who signs describe what is built today and change with the code.

Until a host runs atoom's `state` block, audit's pieces read the same signed documents through the source port ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7)).

**Built:** the four kinds as `audit.config.v1alpha1` (`config/proto/audit/config/v1alpha1/config.proto`), and their loader, the Go module `github.com/truvity/audit/config` ([config/](../../config/README.md)). **Planned:** the declaration of the kinds to atoom's `state` registry (B7), the `table` of `AuditCatalogue`, and the configuration check of the floors, the bucket guard and the tiers ([0010](../decisions/0010-lock-modes-retention-and-compliance-floors.md), [0019](../decisions/0019-floors-are-a-declared-switch.md)).

## The document

- **A document is the signed config format** that atoom's policy loader verifies ([atoom's policy loader](https://github.com/truvity/atoom/blob/master/policy/docs/policy-loader.md)): a JWS whose protected header names the kind and a `seq`. The loader refuses a document that does not verify under the installation's publisher pins, a lower `seq` than the one in force, and the same `seq` with another payload.
- **Who signs** ([0032](../decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). A cloud installation pins a config publisher for each environment, a KMS P-384 key that signs every config kind, and an owner co-signing key that only the owner may use. In the writer's pins file the co-signer's `co_signs` is `[AuditLog]`, so an `AuditLog` needs both signatures and the other kinds need the config publisher's alone. A board pins an owner publisher card as its config publisher. The owner signs today with `audit-config sign` (planned); a delivery pipeline's `config-publish` step or sluis's signing API takes over the config publisher later, never the co-signer.
- **The payload is a JSON object that maps each item's id to the item.** The field names are snake_case, as below. A closed set of words is a string that holds the word. A member that is not a field of the kind is refused.
- **A document is read by the kebab-case name of its kind:** `audit-log`, `audit-catalogue`, `audit-witnesses` and `meter`. The file driver reads `<name>.jws`, and AppConfig reads the configuration profile of that name.

## AuditLog

One document for each project, with one item, `default`.

| Field | Holds | Rule |
|---|---|---|
| `project` | The project | Must equal the writer's project. 1 to 64 letters, digits, `.`, `_` or `-`. |
| `scope` | The scope's name ([0020](../decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7)) | Must equal the writer's scope. The same form as `project`. |
| `bucket` | The project's blob destination | Required. See below. |
| `logs` | The logs of the project | At least one. Each `kind` and `id` once. See below. |
| `products` | The product names the project's writer accepts in `metadata.product.name` | At least one, each once. The writer refuses another. |

`bucket`:

| Field | Holds | Rule |
|---|---|---|
| `driver` | The blob driver, such as `s3` or `fs` | A lower-case word |
| `name` | The bucket's name, as the driver knows it | |
| `lock_mode` | `none`, `removable` or `compliance` | Required. Set by the backend and checked against it ([0010](../decisions/0010-lock-modes-retention-and-compliance-floors.md)). |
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

## AuditWitnesses

One item for each log, whose id is `<kind>/<log id>` of a log of the project's `AuditLog`.

| Field | Holds | Rule |
|---|---|---|
| `witnesses` | Each witness: its `driver` (`none`, `peer`, `external`), its `verifier_key` and its `address` | The verifier key is C2SP signed-note verifier key text, `<name>+<hex key id>+<base64 key>`, each once. The address is an `http` or `https` URL. A `none` witness has neither. |
| `required` | The number of cosignatures a verifier requires | At most the number of witnesses that are not `none` |

## AuditCatalogue

One document for each project, with one item, `default` (a singleton). The fields and numbers are those of the catalogue that sluis signs.

| Field | Holds | Rule |
|---|---|---|
| `release` | The newest release it covers | A semantic version without a `v` |
| `policy` | The version of the schema policy ([action table and catalogue](action-table-and-catalogue.md#the-catalogue)) | At least 1. A reader refuses a version it does not know. |
| `actions` | The action names, `metadata.event_code` of every record the project may emit | At least one, each once: two or more words joined by dots. A word starts with a lower-case letter and holds lower-case letters, digits, `_`, and single `-` inside it (never at its start or end), so `url-shortener.link.create` is an action. |
| `schemas` | The shared definitions, `defs.schema.json`, and `<action>.schema.json` for each action, each a `name` and its `json` | One for each action and the definitions, and nothing else. Each is a JSON object. Whether they compile is the writer's check. |
| `action_meters` | The meters each metered action may carry ([0028](../decisions/0028-the-catalogue-names-the-meters-of-each-action.md)): a list of `{action, meters}`, `meters` being the names of `Meter` items | Optional. Each `action` one of `actions` and listed once; at least one meter, each once. An action with no entry carries no usage. Whether a `Meter` document declares each meter is the writer's check of a message. |

**Planned:** `table`, the action table itself, when its generator moves here ([0023](../decisions/0023-the-fields-of-the-configuration-kinds.md)). The generator then writes `action_meters` from it.

## Meter

One item for each meter, whose id is its name.

| Field | Holds | Rule |
|---|---|---|
| `name` | The CloudEvents `type`. Fixed. | Equals the item's id |
| `unit` | A lower-case word. Fixed. | |
| `kind` | `count` or `gauge`. Fixed. | |
| `combine` | For a gauge: `avg`, `max` or `last` | Required for a gauge, absent for a count |
| `outcomes` | The outcomes it records: `success`, `failure` | Each once. Absent means `success` alone. |
| `retired` | Whether it is retired | |

A meter is a fixed document: a change is a new meter.

The writer reads the `Meter` document with `AuditLog` and `AuditCatalogue`, and checks each usage event against it ([usage event](usage-event.md#what-the-writer-checks)). `audit-writer` requires it when the `AuditLog` declares a usage log, and starts without it otherwise; the loader takes it as an optional kind (`Options.Optional`), and a Meter document once in force is replaced, never withdrawn by its absence.
