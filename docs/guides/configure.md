# Configure

Write the configuration documents, check them with `audit-config`, and put them where the programs read them. This page also says what makes a document refused.

## The documents

| Kind | File name | Who reads it | Needed |
|---|---|---|---|
| `AuditLog` | `audit-log.json` | the writer | Always: the project, its bucket and its logs |
| `AuditCatalogue` | `audit-catalogue.json` | the writer | Always: the actions that the product may record |
| `Meter` | `meter.json` | the writer | When the `AuditLog` declares a `usage` log |
| `AuditErasure` | `audit-erasure.json` | the seal host | Always: the [customers that left](a-customer-leaves.md). It is empty until somebody leaves. |
| `AuditWitnesses` | `audit-witnesses.json` | nobody yet | Planned with the witness |

All fields are in [Configuration kinds](../reference/config-kinds.md).

## How a document looks

Every document is one JSON object with three members:

```json
{"kind": "AuditErasure", "seq": 1, "payload": {"default": {"scope": "dev", "tenants": []}}}
```

- `kind` must be the kind that the file name says.
- `seq` is a positive number. Raise it with every change. A program never goes back to a lower one.
- `payload` maps an item's name to the item. Most kinds have one item, `default`.

Nothing in a document is signed. **The people who may write the place where you keep it decide what audit does.** Review every change in your version control, and give the right to write `AuditLog` and `AuditErasure` to as few people as you can.

## 1. Write the payload

Write only the `payload` value into a file, for example `payload/audit-log.json`. [Install](install.md#3-create-the-configuration) has a working example of `AuditLog`, `AuditCatalogue` and `AuditErasure`. A meter item is its name, mapped to its fields:

```json
{"example.requests": {"name": "example.requests", "unit": "requests", "kind": "count"}}
```

## 2. Check it and make the document

```sh
audit-config render --kind AuditLog --in payload/audit-log.json --seq 1 \
  --project example --scope dev --out config/audit-log.json
```

Expected:

```text
kind: AuditLog
seq: 1
sha384: <a digest of the payload>
```

The command checks the payload by the same rules as the programs. With `--out` it writes the document. A refused payload writes nothing. Without `--out` it only checks. Give `--project` and `--scope` for an `AuditLog`, and `--scope` for an `AuditErasure`, so that a document of another project or scope is refused.

To check a document that already exists, for example in a pull request, add `--document`:

```sh
audit-config render --document --kind AuditLog --in config/audit-log.json --project example --scope dev
```

To change a document, raise `--seq` and name the old document with `--previous`:

```sh
audit-config render --kind AuditErasure --in payload/audit-erasure.json --seq 2 --scope dev \
  --previous published/audit-erasure.json --out config/audit-erasure.json
```

Run this form in the review of every change of an `AuditErasure`.

| Exit status | Meaning |
|---|---|
| 0 | The document is good |
| 1 | A failure, such as a file that cannot be read |
| 2 | A wrong flag |
| 3 | The document or payload is refused |

## 3. Publish it

Put the documents where the programs read them:

- `--config-dir DIR`: a directory with the files above, readable by the users of both programs. For example `sudo install -m 0644 config/*.json /etc/audit/config/` ([Install](install.md#3-create-the-configuration)).
- `--source-appconfig APP/ENV`: AWS AppConfig, with one configuration profile for each kind, named as the file without `.json`.

Each program takes exactly one of the two flags.

**The writer reads its documents once, when it starts.** Restart it after you publish a new `AuditLog`, `AuditCatalogue` or `Meter`. Publish an action before the products send it, and restart the writer in between. **The seal host follows its `AuditErasure` while it runs.** No restart is needed.

## What makes a document refused

An error names the kind, the item, the field and the rule, and never a value of the document.

| Refused | Example message |
|---|---|
| A member that the kind does not have, a wrong type, or a member twice | `the item does not fit the kind: an unknown member, a wrong type or a member twice` |
| A document of another kind under this name | `kind is not the kind asked for` |
| An `AuditLog` of another project or scope than the writer's | `auditlog: default.project: is not the one of --project` |
| A `seq` that is not higher than the one before | `the seq is not higher than the one of --previous` |
| An `AuditErasure` without a line of the one before | `an erasure is never taken back` |
| A `seq` that is 0 or 2^53 or more, or a document with a fourth member | |
| A catalogue whose schemas do not compile, or an action name that is not two or more lower-case words joined by dots | |

A running seal host also refuses a document with the same `seq` as the one in force but another payload.

**When a running seal host reads a refused document,** it logs an error and keeps the one that it has. **A program that starts with a missing or refused document does not start.** `audit-writer check` with the writer's flags finds this before a start.

## What was tested

`render` was run with the 0.36.0 `audit-config` for `AuditLog`, `AuditCatalogue`, `AuditErasure` and `Meter`, with `--document`, `--previous`, and the refusals that have an example message above. The seal host took a changed `AuditErasure` from a directory while it ran. AWS AppConfig was not run.
