# Install

This guide takes you from the released programs to a running writer and seal host. It shows how to get and check the programs, what to create in your storage, and how to start and stop them.

To only look at audit, with no cloud account, use [a test installation on one machine](../examples/one-machine.md).

audit is early. **Keep no production records in it yet.** The keys that encrypt the records cannot be backed up and restored yet, so a lost key store means lost details ([Restore](restore.md)).

There is no Helm chart and no ready deployment. The writer has no health port and publishes no metrics. You run the programs with your own tools.

## What you need

| What | For |
|---|---|
| A NATS server with JetStream | The queue between your product and the writer |
| Object storage: an Amazon S3 bucket with Object Lock | The log |
| A key service: AWS KMS, with two keys | The key that wraps the data keys, and the key that signs the log |
| An Amazon DynamoDB table | The wrapped data keys |
| Linux on amd64 or arm64 | The programs |
| The drivers for NATS, Amazon S3, AWS KMS and DynamoDB | They come inside audit's programs. They are atoom's ([atoom.id](https://atoom.id)). You install nothing more. |

There are three programs:

- `audit-writer` takes messages from the queue and writes the log.
- `audit-seal` holds the keys. It is the **seal host**. The writer asks it to encrypt and to sign, and it refuses the writer every request to decrypt.
- `audit-config` checks the configuration documents.

The guide uses one example: the project `example`, the scope `dev`, and the installation `dev-example`.

- A **project** is one product with its own log and writer.
- A **scope** is a group of projects that share keys and policy, usually the products that one vendor runs for one client company. A seal host serves one scope. Its name is yours to choose; this guide calls it `dev`.
- An **installation** is one scope in one environment, with its seal host and writers.

The other words are in the [glossary](../reference/glossary.md).

## 1. Get the programs

Choose a version on the [releases page](https://github.com/truvity/audit/releases), and set it in your shell:

```sh
VERSION=<a version from the releases page, without the v>
```

### Archives

```sh
gh release download "v$VERSION" -R truvity/audit \
  -p "*_${VERSION}_linux_amd64.tar.gz" -p "*_${VERSION}_linux_amd64.tar.gz.sha256"
sha256sum -c ./*.sha256
```

Expected: `OK` for each of the three archives.

Check who built a file. The release workflow of this repository signs a statement about every released file:

```sh
gh attestation verify "audit-writer_${VERSION}_linux_amd64.tar.gz" -R truvity/audit
```

Expected: exit status 0. Run it for each file that you use. Then unpack:

```sh
mkdir bin
for f in ./*_linux_amd64.tar.gz; do tar -xzf "$f" -C bin --overwrite; done
sudo install -m 0755 bin/audit-writer bin/audit-seal bin/audit-config /usr/local/bin/
audit-writer version
```

Expected: the version that you chose. The rest of the guide names the programs without a path.

### Packages

Each program has a `.deb` and an `.rpm` package, such as `audit-writer_<version>-1_amd64.deb`. A package puts the program in `/usr/bin`. It makes no user, no directory and no service unit. Check the file as above, then install it with your package tool.

### Images

```sh
docker pull "ghcr.io/truvity/audit/images/audit-writer:$VERSION"
```

The other two images are `audit-seal` and `audit-config`. The asset `release-images.txt` of the release holds the digest of each image. Compare it with the digest that `docker pull` prints. Each image runs as the user 65532, and every setting is a flag.

Images of releases after 0.36.0 also carry a signed statement ([verify an image](../release.md#verify-an-image)):

```sh
gh attestation verify "oci://ghcr.io/truvity/audit/images/audit-writer:$VERSION" -R truvity/audit
```

For version 0.36.0 and older, this command answers that it found nothing (404). Their archives and packages do carry the statement.

## 2. Make the storage, the keys and the queue

### The bucket

Make one bucket for the project, with Object Lock switched on:

```sh
aws s3api create-bucket --bucket example-audit --object-lock-enabled-for-bucket \
  --create-bucket-configuration LocationConstraint=eu-west-1
```

Object Lock keeps objects from deletion for a time that you set. audit declares a lock mode and a retention in the configuration, but it does not set or check either one on the bucket. You set the bucket's default retention.

A lock in **compliance** mode cannot be taken back: nobody, also not the account's root user, can delete an object or shorten its time before the time is over. For a test, use **governance** mode and one day:

```sh
aws s3api put-object-lock-configuration --bucket example-audit --object-lock-configuration \
  '{"ObjectLockEnabled":"Enabled","Rule":{"DefaultRetention":{"Mode":"GOVERNANCE","Days":1}}}'
```

In governance mode, a user with the right `s3:BypassGovernanceRetention` can still delete an object early, by naming its version and passing `--bypass-governance-retention` to `aws s3api delete-object`. Once your test is done and you keep real records, set your log's retention in `COMPLIANCE` mode.

The writer's credentials need to list, read and write objects in this bucket. It takes its region and credentials from the AWS SDK's usual settings.

### The table of wrapped keys

The seal host keeps every data key only in wrapped (encrypted) form, in this table:

```sh
aws dynamodb create-table --table-name example-audit-wraps \
  --attribute-definitions AttributeName=pk,AttributeType=B AttributeName=sk,AttributeType=B \
  --key-schema AttributeName=pk,KeyType=HASH AttributeName=sk,KeyType=RANGE \
  --billing-mode PAY_PER_REQUEST
aws dynamodb update-time-to-live --table-name example-audit-wraps \
  --time-to-live-specification Enabled=true,AttributeName=ttl
```

A lost table means records that nobody can open. Switch on deletion protection.

The seal host's credentials need the rights that atoom's [`store/dynamodb`](https://atoom.id/store/dynamodb) names, on this table. `dynamodb:ConditionCheckItem` is one of them, beside the rights to read and to write.

### The two keys, and a recovery key

Follow [Keys and recovery](keys-and-recovery.md) now, before you start the seal host for the first time. It makes the two KMS keys and a recovery key. A record that is written before the recovery key exists does not get it.

### The stream and the consumer

The writer reads a durable JetStream consumer that you make. These rules matter:

| Setting | Value | Why |
|---|---|---|
| Stream: maximum age | 14 days | The writer takes no message that is older |
| Stream: when full, discard | new | A full stream that drops old messages loses them without a sign. One that refuses new messages makes your product see the fault. |
| Consumer: kind | durable, pull | |
| Consumer: acknowledgement | explicit | |
| Consumer: ack wait | more than 30 seconds; 60 is the usual value | The writer does not start with a shorter one |

With the `nats` command line tool:

```sh
nats stream add AUDIT --subjects 'audit.example.>' --storage file --retention limits \
  --max-age 14d --discard new --defaults
nats consumer add AUDIT writer --pull --ack explicit --wait 60s --deliver all --replay instant --defaults
```

Expected: `nats consumer info AUDIT writer` shows `Ack Policy: Explicit` and `Ack Wait: 1m0s`. The subject is an example. Your product's transport driver publishes to a subject that this stream captures. Decide who may publish on the stream: a message that no transport driver wrote is dropped.

## 3. Create the configuration

The writer and the seal host read small JSON documents from one place. The [configure guide](configure.md) explains them. For the example, write three payloads:

```sh
mkdir payload config
cat > payload/audit-log.json <<'EOF'
{"default":{"project":"example","scope":"dev",
 "bucket":{"driver":"s3","name":"example-audit","lock_mode":"compliance"},
 "logs":[{"kind":"audit","id":"main","origin":"audit.example.com/dev/example/audit/main","retention_days":400}],
 "products":["example"]}}
EOF
cat > payload/audit-catalogue.json <<'EOF'
{"default":{"release":"1.0.0","policy":1,"actions":["example.thing.create"],
 "schemas":[{"name":"defs.schema.json","json":"{\"$defs\":{}}"},
            {"name":"example.thing.create.schema.json","json":"{\"type\":\"object\"}"}]}}
EOF
cat > payload/audit-erasure.json <<'EOF'
{"default":{"scope":"dev","tenants":[]}}
EOF
```

Check them and make the documents:

```sh
audit-config render --kind AuditLog --in payload/audit-log.json --seq 1 \
  --project example --scope dev --out config/audit-log.json
audit-config render --kind AuditCatalogue --in payload/audit-catalogue.json --seq 1 \
  --out config/audit-catalogue.json
audit-config render --kind AuditErasure --in payload/audit-erasure.json --seq 1 \
  --scope dev --out config/audit-erasure.json
```

Expected: for each, three lines with the `kind`, the `seq` and a `sha384`, and exit status 0. The `origin` is the name of the log. It ends with `<scope>/<project>/<kind>/<log>`, and you cannot change it later.

The sample says `"lock_mode":"compliance"` and `"retention_days":400`: it declares that every object of this log is locked for 400 days, and nobody can delete it before then. For the test with governance mode above, write `"lock_mode":"removable"`. The writer accepts `none`, `removable` and `compliance`, and only reads the word.

Copy the documents to the place where the programs read them:

```sh
sudo install -d -m 0755 /etc/audit /etc/audit/config
sudo install -m 0644 config/*.json /etc/audit/config/
```

## 4. Start audit-seal

Run the seal host and the writer as **two different users**. The seal host refuses a role for root, for the user 65534 and for its own user. Make the users, their shared group and the directory of the socket:

```sh
sudo groupadd --system --gid 65532 audit-sock
sudo useradd --system --uid 65531 --gid audit-sock --no-create-home --shell /usr/sbin/nologin audit-seal
sudo useradd --system --uid 65533 --gid audit-sock --no-create-home --shell /usr/sbin/nologin audit-writer
sudo install -d -o audit-seal -g audit-sock -m 0750 /run/audit-seal
```

`useradd` warns that these user ids are above its range for system users. That is expected. The directory belongs to the seal host's user. The group can read and search it, but not write it. `/run` is emptied at a restart of the machine, so a service unit has to make the directory again.

Copy the public half of the recovery key ([Keys and recovery](keys-and-recovery.md)) to the host:

```sh
sudo install -m 0644 recovery.pem /etc/audit/recovery.pem
```

Start the seal host as its user:

```sh
sudo env AWS_REGION=eu-west-1 prlimit --memlock=unlimited:unlimited \
  setpriv --reuid=audit-seal --regid=audit-sock --clear-groups \
  audit-seal serve \
  --socket /run/audit-seal/seal.sock --socket-gid 65532 \
  --caller 65533=writer:example \
  --installation dev-example --scope dev \
  --config-dir /etc/audit/config \
  --key-driver awskms --kms-alias-prefix example/audit \
  --store-driver dynamodb --dynamodb-table example-audit-wraps \
  --recovery-key /etc/audit/recovery.pem
```

`--caller 65533=writer:example` means: the process with the user id 65533 (the user `audit-writer`) may act as the writer of the project `example`. The seal host refuses every other user. Name one `--caller` for each writer.

`sudo` drops your environment, so give the region and any credentials of the AWS SDK after `env`, or let the machine's role supply the credentials.

Choose `--installation` with care. It is part of the derivation of every wrapped key, so a seal host with another name cannot open what this one wrapped.

For a test installation only, `--key-driver software --key-dir DIR` keeps the keys in files in a directory with mode 0700, in place of KMS.

The seal host locks its memory before it opens a key. Give it an unlimited locked memory: `prlimit` as above, `LimitMEMLOCK=infinity` in a systemd unit, or `--ulimit memlock=-1` for a container. It does not start when it cannot protect its memory.

**See that it is ready.** Its log, one JSON object per line, ends with:

```text
"msg":"audit-seal is protected" ...
"msg":"the list of erased tenants in force","seq":1,"tenants":0
"msg":"a recovery key is given: new data keys are wrapped for it; data keys made before do not get it" ...
"msg":"audit-seal serves","socket":"/run/audit-seal/seal.sock" ...
```

The socket file now exists. The seal host can also listen on the network with TLS, for Kubernetes ([on the network](../../seal/README.md#on-the-network)). Only that form has a health port.

## 5. Start audit-writer

In a second terminal, put the settings of the writer in one variable. Then let the writer check them, as its own user. `check` reads what a start reads and writes nothing:

```sh
settings="--project example --scope dev
  --transport-nats nats://nats.example.internal:4222 --nats-stream AUDIT --nats-consumer writer
  --blob-s3 example-audit
  --config-dir /etc/audit/config
  --seal-socket /run/audit-seal/seal.sock"

sudo env AWS_REGION=eu-west-1 setpriv --reuid=audit-writer --regid=audit-sock --clear-groups \
  audit-writer check $settings
```

Expected: exit status 0 and one line with the message `the log key`. The exit status is 3 when the writer could not start with these settings, 2 when a flag is wrong, and 1 when another step fails, such as the connection to NATS. The message says what is wrong.

Then start it, with the same settings and `serve` in place of `check`:

```sh
sudo env AWS_REGION=eu-west-1 setpriv --reuid=audit-writer --regid=audit-sock --clear-groups \
  audit-writer serve $settings
```

For NATS with a login, add `--nats-creds FILE` or `--nats-token-file FILE`. Both need TLS (`tls://` servers, or `--nats-ca`). To run two replicas of which one writes, add a [lease](../../writer/README.md). All flags are in [Commands](../reference/commands.md).

**See that it is ready.** The writer logs, once for each log:

```text
INFO the log key log=audit/main origin=audit.example.com/dev/example/audit/main verifier_key="audit.example.com/dev/example/audit/main+...+..."
```

Keep the value of `verifier_key`. You need it to [verify the log](../runbooks/verify-a-log.md). The writer logs nothing more while it is idle.

## 6. Send a first record and check the log

[Connect a product](connect-a-product.md). Then [verify the log](../runbooks/verify-a-log.md). After one record the check names two entries: the record, and one **seal entry** that closes the batch.

## 7. Stop

Send `SIGTERM` (or `Ctrl-C`) to the writer, then to the seal host. Each ends with exit status 0. Messages that are not yet written stay in the stream, and the writer takes them at the next start.

Set [the alerts](../reference/telemetry-and-alerts.md) before the first real message.

## What was tested

Steps 3 to 7 were run with the 0.36.0 programs against a NATS server, an S3-compatible server, DynamoDB Local and the software key driver. The user, group, copy and start commands of steps 1, 3, 4 and 5 were run as root in a Debian container, without `sudo` itself. The commands for the table, the bucket, the stream and the consumer were run against the local servers, and so was the governance retention command with its early delete. One record was sent and verified ([on one machine](../examples/one-machine.md)).

These were not run: anything against Amazon S3, DynamoDB or AWS KMS, the installation of a package, a systemd unit, and the network form of the seal host.
