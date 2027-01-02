# A record accepted, a record refused

A product may record only the actions that its catalogue lists. This page shows the command that checks a record as the writer would, with its answer for a listed action and for an action that is not listed.

The writer is the program that adds records to the log. The catalogue is the list of a product's actions and of the form of each one ([glossary](../reference/glossary.md)). The command is `audit-writer try`. It stores nothing.

## What you need

- `audit-writer` 0.36.0 or newer ([how to install](../guides/install.md), or the files of the [releases](https://github.com/truvity/audit/releases));
- `jq` and `bash`, on Linux (the commands use the GNU forms of `date` and `base64`);
- an empty folder.

## Make the documents

The writer reads two documents: the `AuditLog`, which names the log, and the `AuditCatalogue`. Here the catalogue lists one action, `example.thing.create`. All names are made up.

The last part makes a small shell function. `try_action NAME` builds one record with the action `NAME`, as a product would send it, and gives it to `audit-writer try`.

```sh
mkdir config
cat > config/audit-log.json <<'EOF'
{"kind":"AuditLog","seq":1,"payload":{"default":{"project":"example","scope":"dev",
 "bucket":{"driver":"s3","name":"example-audit","lock_mode":"compliance"},
 "logs":[{"kind":"audit","id":"main","origin":"audit.example.com/dev/example/audit/main","retention_days":400}],
 "products":["example"]}}}
EOF
cat > config/audit-catalogue.json <<'EOF'
{"kind":"AuditCatalogue","seq":1,"payload":{"default":{"release":"1.0.0","policy":1,"actions":["example.thing.create"],
 "schemas":[{"name":"defs.schema.json","json":"{\"$defs\":{}}"},
            {"name":"example.thing.create.schema.json","json":"{\"type\":\"object\"}"}]}}}
EOF

try_action() {
  # A UUIDv7 and a time of now, and a record in canonical form (jq -cS sorts the members).
  now=$(date +%s%3N)
  id=$(printf '%08x-%04x-7000-8000-000000000000' $((now >> 16)) $((now & 65535)))
  record=$(jq -cSnj --arg id "$id" --arg action "$1" --argjson now "$now" '{activity_id: 1, class_uid: 6003,
    status_id: 1, time: $now, actor: {user: {type_id: 3, uid: "key@dev"}},
    metadata: {uid: $id, event_code: $action, log_name: "dev", product: {name: "example", version: "1.0.0"}}}')
  payload=$(printf %s "$record" | base64 -w0)
  printf '{"emitter":"key@dev","message":{"id":"%s","payload":"%s"}}\n' "$id" "$payload" |
    audit-writer try --project example --scope dev --config-dir config
}
```

## The action is in the catalogue

```sh
try_action example.thing.create
```

```text
line 1: would be accepted (checked, nothing was stored)
summary: 1 would be accepted, 0 would be refused, 0 unreadable (checked, nothing was stored)
not checked: repeats, the sealing, the queue, the settings of the deployed driver, erased tenants
result: passed (checked, nothing was stored)
```

Exit status: 0.

## The action is not in the catalogue

The same record, with the action `example.thing.delete`.

```sh
try_action example.thing.delete
```

```text
line 1: would be refused: reason action, path metadata.event_code (checked, nothing was stored)
summary: 0 would be accepted, 1 would be refused, 0 unreadable (checked, nothing was stored)
not checked: repeats, the sealing, the queue, the settings of the deployed driver, erased tenants
result: failed: refusals: 1 (checked, nothing was stored)
```

Exit status: 1.

The answer names the reason (`action`) and the place in the record (`metadata.event_code`). It never prints a value from the record. So you can run this command in the tests of your product: the exit status is 0 only when every record would be accepted.

## What the command does not check

- **Repeats:** a record that the writer already has.
- **The sealing:** the encryption of the record and the signature of the log.
- **The queue** between your product and the writer.
- **The settings of the deployed driver**, which is the part that brings messages to the writer. Here the sender name `key@dev` is typed by hand. A test of your product should take the message from the real driver ([how](../../writer/README.md#the-input)).
- **Erased tenants:** customers whose keys were erased. Give the file `audit-erasure.json` to check them too.

All flags and exit statuses are in the [writer's page](../../writer/README.md#audit-writer-try).
