# 0023. The fields of the configuration kinds

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30). Partly supersedes [0015](0015-configuration-kinds.md). Partly superseded by [0028](0028-the-catalogue-names-the-meters-of-each-action.md): `AuditCatalogue` also carries `action_meters`, the meters of each action. Partly superseded by [0049](0049-the-names-in-a-usage-event-have-one-form.md): the forms of a meter's name and unit in a `Meter` document are narrower.

## Context

[0015](0015-configuration-kinds.md) declares four kinds, `AuditLog`, `AuditWitnesses`, `AuditCatalogue` and `Meter`, and [config kinds](../reference/config-kinds.md) lists the fields the records require. That page left **"Open: the exact field names and the schemas."** [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) moves the writer here first and makes audit own the schemas now, as `audit.config.v1alpha1` in protobuf, with the JSON form that the signed payload carries.

Writing the schemas met questions that no record answers, and places where the page and the kinds that sluis signs today disagree:

- **A log has no id and no origin on the page.** The writer needs both: the log's prefix in the bucket is `<kind>/<log>/`, and the origin line of its checkpoints is `<host>/<scope>/<project>/<kind>/<log>` ([0008](0008-the-log.md)). No document or flag of 0020 names the host. sluis's `AuditLog` declares an `id` and an `origin` for each log.
- **The page puts the lock mode on each log.** [0010](0010-lock-modes-retention-and-compliance-floors.md) puts it on the project's bucket, which the backend sets, and sluis declares one `lock_mode` for the project.
- **The page has no `project` and says "one item for each project".** sluis's document has the one item `default`, with the project inside it.
- **`bucket` holds "its driver, bucket and settings".** Only `bucket_guard` and `breakglass_roles` are defined. 0020 makes the writer's blob a start-up flag.
- **`retention` is "in days or as the profile's rule".** No record defines the profile's rule.
- **`tiers` are "age and storage class".** No record gives the age's unit or the words of a class.
- **`AuditCatalogue` carries "the action table".** sluis's catalogue carries the action names, and the writer reads only the names. The table's format is fixed only when its generator moves here ([action table](../reference/action-table-and-catalogue.md)).
- **`AuditWitnesses` has a witness's "verifier key" and "address",** with no form for either, and "one item for each log" with no id for the item.
- **The JSON form** of a closed set of words, the field names and the layout of the payload are not written anywhere in audit.

## Decision

The maintainer decided each question as recommended (2026-11-30).

- **A log declares its `id` and its `origin`.** The loader checks that the origin ends with `/<scope>/<project>/<kind>/<id>` of the same document, after a non-empty host.
- **The lock mode is the project's, once, on the bucket:** `bucket.lock_mode`, `none`, `removable` or `compliance`.
- **`AuditLog` has one item, `default`, with `project` inside it,** beside the scope's name that 0020 added. The writer checks both against its flags. `AuditCatalogue` keeps its one item `default`.
- **`bucket` is typed:** `driver`, `name`, `lock_mode`, `bucket_guard` and `breakglass_roles`, and no free settings. The writer's blob flags stay its connection settings. The document's bucket is what a check compares them with.
- **A log's retention is `retention_days`,** a whole number of days.
- **A tier is `{after_days, storage_class}`:** an age in days, and the class in the driver's own words. The check that the driver has the class is the configuration check's ([0010](0010-lock-modes-retention-and-compliance-floors.md)).
- **`AuditCatalogue` carries the action names, `actions`, now,** with `release`, `policy` and `schemas` (each a `name` and its `json`). The table is added as `table` when its generator moves here.
- **`AuditWitnesses` is `{witnesses[{driver, verifier_key, address}], required}`, one item for each log, with the id `<kind>/<log id>`.** The verifier key is C2SP signed-note verifier key text, and the address is a URL. A witness of the driver `none` has neither.
- **The JSON form follows the signed config that sluis signs:** the payload is an object that maps each item's id to the item; the field names are snake_case; a closed set of words is a string that holds the word, not a protobuf enum. A `Meter` item's id is its name.

The fields, their words and their bounds are in [config kinds](../reference/config-kinds.md), and the schema is `config/proto/audit/config/v1alpha1/config.proto` ([config/](../../config/README.md)).

**What this record overtakes in 0015 and in the page.** "Open: the exact field names and the schemas" is decided as above. The page's `lock` of each log now reads `bucket.lock_mode` of the project. `retention` now reads `retention_days`, and "as the profile's rule" is gone. The page's `table` of `AuditCatalogue` now reads `actions` until the generator moves. Everything else in 0015 stands: the four kinds, signed and reviewed, written by none of the pieces.

### Built and planned

Built: the four kinds in `audit.config.v1alpha1`, and the Go module `github.com/truvity/audit/config`, which reads the documents through atoom's source port (`source/file` or `source/appconfig`, exactly one), verifies each with atoom's `policy.VerifyDocument`, refuses a document that does not verify, whose seq went back or that does not fit its kind, and keeps the last good set. Planned: the `table` of `AuditCatalogue` with its generator, the configuration check of the floors, the bucket guard and the tiers, and the declaration of the kinds to atoom's `state` registry (B7).

## Consequences

- The writer reads a typed `AuditLog` and `AuditCatalogue` from this repository's module and does not depend on sluis's kinds.
- sluis's signed `AuditLog` does not parse as audit's: its lock mode moves under `bucket`, and it gains `scope`, `bucket` and `products`. sluis re-signs it in this shape before it switches to audit's writer (0020). Its `AuditCatalogue` has the same fields and numbers.
- The origin is in the signed document, and every segment after the host is checked against the same document. The host is not checked, so two logs of one project may name different hosts.
- The JSON keeps the words of the records, so a reviewer reads `compliance` and `enforce` in the document as in the records.
- A new field of a kind is a change of `v1alpha1`, which may still change before `v1`.

## Roads not taken

- **The origin derived from a declared host** (a new `host` field) **or from a writer flag.** One source of truth for the host, but a field or a flag that no record named, and with a flag the origin is no longer in the signed document.
- **The lock mode on each log,** as the page had it. The backend sets one lock for the bucket, and the logs share the bucket.
- **The item keyed by the project's name, with or without a `project` field.** A document holds one project, so the key would repeat what the field says, or the field would repeat the key.
- **Free settings on the bucket (`map<string, string>`), or no `bucket` until the checks are built.** The first is a field that no reviewer can read the meaning of. The second leaves the guard and the roles with no place to be declared.
- **Retention as a choice between days and a profile, or as a duration text.** No record defines the profile's rule, and a duration in hours or minutes has no use for a retention.
- **The action table as JSON text, or as a typed message, now.** Its format is open until the generator moves, and the writer reads only the names.
- **Leaving `AuditWitnesses` to the witness's step.** 0020 asks for the four kinds here, and a log's witnesses are declared before a witness runs.
- **Protobuf enums.** Their JSON is the enum value's name, such as `LOCK_MODE_COMPLIANCE`, and not the record's word.
