# Commands and flags

This page lists every command and flag of the three programs of audit: `audit-writer`, `audit-seal` and `audit-config`. It is made from the help texts of the programs, and a test keeps it equal to them.

What a released version does not have yet is marked "comes with the next release". `PROGRAM COMMAND -h` prints the help text of a command. The settings of the programs are these flags.
<!-- Made by writer/internal/commandsref. Do not edit: run go test ./internal/commandsref -write-commands in writer/. -->

## audit-writer

The writer adds the records of one project to its log. The [writer's page](../../writer/README.md) says how it works.

### audit-writer serve

Runs the writer: it takes the messages of one project from the queue, adds the records to the log and has each checkpoint of the log signed.

| Flag | What it does |
|---|---|
| `--blob-s3 string` | the project's bucket, written through atoom's blob/s3 in the process |
| `--blob-s3-path-style` | address the bucket in the path (a server of S3's protocol on one host) |
| `--blob-s3-prefix string` | the key prefix in the bucket: empty, or path segments ending in / |
| `--blob-socket string` | the socket of a blob driver beside the process, such as blob/fs on a board |
| `--config-dir string` | the directory of the plain configuration documents, \<kind>.json (source/file) |
| `--instance string` | the name of this writer in the entries it stamps: the replica's name; the host name by default |
| `--lease-duration duration` | how long the lease lasts after a renewal (default 30s) |
| `--lease-dynamodb-table string` | the DynamoDB table of the lease (with --lease-store dynamodb) |
| `--lease-postgres-dsn-file string` | a file holding the libpq connection string of the lease's PostgreSQL, read at the start; it must say sslmode=verify-full, and PG\* environment variables are ignored (with --lease-store postgres) |
| `--lease-postgres-password-file string` | a file holding the password, read at each new connection; it replaces the connection string's (with --lease-store postgres) |
| `--lease-postgres-schema string` | the PostgreSQL schema of the store's tables, which the deployment made (with --lease-store postgres) (default "atoom_store") |
| `--lease-renew duration` | how often the holder renews the lease: at most a third of it (default 10s) |
| `--lease-skew duration` | the margin a standby waits past the lease on its own clock before it takes the lease over; more than zero (default 5s) |
| `--lease-store string` | run under a lease in this store: dynamodb or postgres (linked) or socket (a driver beside the process); none writes alone |
| `--lease-store-socket string` | the socket of the lease's store driver (with --lease-store socket) |
| `--nats-ca string` | a PEM file of the CAs that sign the server's certificate |
| `--nats-consumer string` | the writer's durable consumer, which the deployment made (with --transport-nats) |
| `--nats-creds string` | a NATS credentials file (user JWT and seed) |
| `--nats-stream string` | the JetStream stream of the project (with --transport-nats) |
| `--nats-tls-server-name string` | the name the server's certificate must hold, when it is not the host of the URL (with TLS only) |
| `--nats-token-file string` | a file holding the token to present, read at every connect |
| `--project string` | the project this writer serves (required); its AuditLog must name it |
| `--scope string` | the scope this writer serves (required); its AuditLog must name it |
| `--seal-ca string` | a PEM file of the CAs that sign the seal host's certificate, read again when it changes (with --seal-url) |
| `--seal-socket string` | the socket of the writer's seal host beside the process (this or --seal-url) |
| `--seal-tls-server-name string` | the name the seal host's certificate must hold, when it is not the host of --seal-url |
| `--seal-token-file string` | the file of the projected ServiceAccount token sent to the seal host, read at every call (with --seal-url) |
| `--seal-url string` | the https URL of the project's seal host on the network, https://HOST:PORT (this or --seal-socket) |
| `--source-appconfig string` | the AppConfig application and environment of the configuration documents, as APP/ENV (source/appconfig) |
| `--transport-nats string` | the NATS server or servers, comma separated: read the project's JetStream consumer in the process |
| `--transport-socket string` | the receive socket of a transport driver beside the process, such as the spool |
| `--usage-nats-stream string` | the JetStream stream of the consumption stream, which the deployment made (with --transport-nats and --usage-nats-subject); off when no consumption stream is named |
| `--usage-nats-subject string` | the subject the usage events are published to, \<ns>.usage.\<product> (with --usage-nats-stream) |
| `--usage-socket string` | the emit socket of a transport driver beside the process, such as the spool, for the consumption stream (this or --usage-nats-stream) |
| `--workload-emitters value` | the emitters allowed to write a verified workload caller (actor type 4) as the actor of a record, and a gate's refusal (actor unknown, type 0, on class 6003 with the status Failure), comma separated, each \<component>@\<scope> with this writer's scope: the gate of the scope; none by default, which refuses every such record |

### audit-writer check

Reads what a start of `serve` reads, and writes nothing. It takes the flags of `serve`.

| Flag | What it does |
|---|---|
| `--blob-s3 string` | the project's bucket, written through atoom's blob/s3 in the process |
| `--blob-s3-path-style` | address the bucket in the path (a server of S3's protocol on one host) |
| `--blob-s3-prefix string` | the key prefix in the bucket: empty, or path segments ending in / |
| `--blob-socket string` | the socket of a blob driver beside the process, such as blob/fs on a board |
| `--config-dir string` | the directory of the plain configuration documents, \<kind>.json (source/file) |
| `--instance string` | the name of this writer in the entries it stamps: the replica's name; the host name by default |
| `--lease-duration duration` | how long the lease lasts after a renewal (default 30s) |
| `--lease-dynamodb-table string` | the DynamoDB table of the lease (with --lease-store dynamodb) |
| `--lease-postgres-dsn-file string` | a file holding the libpq connection string of the lease's PostgreSQL, read at the start; it must say sslmode=verify-full, and PG\* environment variables are ignored (with --lease-store postgres) |
| `--lease-postgres-password-file string` | a file holding the password, read at each new connection; it replaces the connection string's (with --lease-store postgres) |
| `--lease-postgres-schema string` | the PostgreSQL schema of the store's tables, which the deployment made (with --lease-store postgres) (default "atoom_store") |
| `--lease-renew duration` | how often the holder renews the lease: at most a third of it (default 10s) |
| `--lease-skew duration` | the margin a standby waits past the lease on its own clock before it takes the lease over; more than zero (default 5s) |
| `--lease-store string` | run under a lease in this store: dynamodb or postgres (linked) or socket (a driver beside the process); none writes alone |
| `--lease-store-socket string` | the socket of the lease's store driver (with --lease-store socket) |
| `--nats-ca string` | a PEM file of the CAs that sign the server's certificate |
| `--nats-consumer string` | the writer's durable consumer, which the deployment made (with --transport-nats) |
| `--nats-creds string` | a NATS credentials file (user JWT and seed) |
| `--nats-stream string` | the JetStream stream of the project (with --transport-nats) |
| `--nats-tls-server-name string` | the name the server's certificate must hold, when it is not the host of the URL (with TLS only) |
| `--nats-token-file string` | a file holding the token to present, read at every connect |
| `--project string` | the project this writer serves (required); its AuditLog must name it |
| `--scope string` | the scope this writer serves (required); its AuditLog must name it |
| `--seal-ca string` | a PEM file of the CAs that sign the seal host's certificate, read again when it changes (with --seal-url) |
| `--seal-socket string` | the socket of the writer's seal host beside the process (this or --seal-url) |
| `--seal-tls-server-name string` | the name the seal host's certificate must hold, when it is not the host of --seal-url |
| `--seal-token-file string` | the file of the projected ServiceAccount token sent to the seal host, read at every call (with --seal-url) |
| `--seal-url string` | the https URL of the project's seal host on the network, https://HOST:PORT (this or --seal-socket) |
| `--source-appconfig string` | the AppConfig application and environment of the configuration documents, as APP/ENV (source/appconfig) |
| `--transport-nats string` | the NATS server or servers, comma separated: read the project's JetStream consumer in the process |
| `--transport-socket string` | the receive socket of a transport driver beside the process, such as the spool |
| `--usage-nats-stream string` | the JetStream stream of the consumption stream, which the deployment made (with --transport-nats and --usage-nats-subject); off when no consumption stream is named |
| `--usage-nats-subject string` | the subject the usage events are published to, \<ns>.usage.\<product> (with --usage-nats-stream) |
| `--usage-socket string` | the emit socket of a transport driver beside the process, such as the spool, for the consumption stream (this or --usage-nats-stream) |
| `--workload-emitters value` | the emitters allowed to write a verified workload caller (actor type 4) as the actor of a record, and a gate's refusal (actor unknown, type 0, on class 6003 with the status Failure), comma separated, each \<component>@\<scope> with this writer's scope: the gate of the scope; none by default, which refuses every such record |

### audit-writer try

Checks messages by the rules of the writer, and stores nothing ([example](../examples/a-record.md)).

| Flag | What it does |
|---|---|
| `--config-dir string` | the directory of the plain configuration documents, \<kind>.json (required) |
| `--input string` | the file of the deliveries, one in JSON per line; - is standard input (default "-") |
| `--output string` | the form of the answers: text, or json (one object per line) (default "text") |
| `--project string` | the project of the writer whose rules judge (required); its AuditLog must name it |
| `--scope string` | the scope of that writer (required); its AuditLog must name it |
| `--workload-emitters value` | the writer's --workload-emitters: comma separated \<component>@\<scope>; none by default |

### audit-writer verify

Checks a log from a copy of its files ([example](../examples/a-log.md)).

```text
usage: audit-writer verify (--key VERIFIER_KEY | --key-file FILE) [--origin ORIGIN] DIRECTORY

Checks a tiled log from a copy of its files: DIRECTORY holds the objects of one <kind>/<log>/ prefix of the project's
bucket. It opens no record and needs no network, no cloud credentials and no key but the log's public verifier key.
Take that key from somewhere other than the bucket.

Copy a log that is being written in this order: the checkpoint and checkpoints/ first, then tile/. A copy may then hold
later entries than its newest checkpoint; they are not checked, and the output says so.

This is the form that `audit verify` has until the program audit exists.

Exit status: 0 the log verifies, 1 it does not or cannot be read, 2 a usage error.
```

| Flag | What it does |
|---|---|
| `--key string` | the verifier key of the log: name+hash+key, as a C2SP signed-note verifier key |
| `--key-file string` | a file that holds the verifier key |
| `--origin string` | the origin line the checkpoints must name; any when empty |

### audit-writer version

Prints the version. `--version` does the same.

No flags.

## audit-seal

audit-seal holds the keys. It encrypts records and signs checkpoints. Its [page](../../seal/README.md) says how it works.

### audit-seal serve

Runs the program that holds the keys, for the callers that you name.

| Flag | What it does |
|---|---|
| `--caller value` | a caller and the project it acts for: UID=ROLE:PROJECT on the socket, sa:\<namespace>/\<name>=ROLE:PROJECT on the network, CANONICAL=ROLE:PROJECT with --issuer; the role writer or emitter (repeatable, at least one) |
| `--caller-calls-per-second int` | the calls each caller may make in a second, in this process (default 1000) |
| `--caller-new-keys-per-hour int` | the data keys each caller may make in an hour, in this process (default 1000) |
| `--config-dir string` | the directory of the configuration documents: audit-erasure.json, the tenants whose keys are erased (this or --source-appconfig) |
| `--dynamodb-table string` | the DynamoDB table of the wraps (required with --store-driver dynamodb) |
| `--health-listen string` | the TCP address of the health port, host:port: GET /readyz and /livez (with --listen) |
| `--installation string` | the installation's name in every wrap's key derivation, and in the audience of its tokens; every seal host of an installation names the same (required) |
| `--issuer value` | an issuer of the list, in place of --token-issuer: name=LABEL,iss=ISSUER,alg=ALG[,alg=ALG]...[,typ=none\|JWT\|at+jwt]...[,max-lifetime=300s][,skew=60s][,jwks-url=URL][,jwks-ca=FILE][,jwks-bearer-file=FILE][,allow-private=true] (repeatable, with --listen) |
| `--issuer-subject value` | a caller an issuer vouches for, LABEL:SUBJECT=CANONICAL: the token's sub mapped to its canonical workload name (repeatable, with --issuer) |
| `--key-dir string` | the state directory of the software key driver, mode 0700 (required with --key-driver software) |
| `--key-driver string` | the key driver of the wrapping key and the log key: software or awskms (required) |
| `--kms-alias-prefix string` | the prefix of the KMS aliases, alias/\<prefix>/\<purpose>; empty is the driver's default |
| `--kms-key value` | the KMS key of a purpose, PURPOSE=KEY (a key ID, key ARN or alias name), over its alias (repeatable) |
| `--listen string` | the TCP address of the network listener, host:port |
| `--no-recovery-key` | start without a recovery key, for a test installation whose records may be thrown away (this or --recovery-key) |
| `--pseudonym-label value` | the domain label of a project's pseudonyms, PROJECT=LABEL (repeatable, one for each project with an emitter) |
| `--recovery-key value` | a file with the public half of a P-384 recovery key (SPKI PEM): every new data key is wrapped for it too (repeatable) |
| `--scope string` | the scope of the installation, which every address and every log's origin names (required) |
| `--self string` | audit-seal's own ServiceAccount, sa:\<namespace>/\<name>, or with --issuer its canonical name, which no caller may be (required with --listen) |
| `--socket string` | the UNIX socket to serve the seal port on (this or --listen) |
| `--socket-gid value` | the group of the socket, so that the callers' containers can open it; the default mode is then 0660 |
| `--socket-mode string` | the mode of the socket, octal (default 0600, or 0660 with --socket-gid) |
| `--source-appconfig string` | the AppConfig application and environment of the configuration documents, as APP/ENV |
| `--spiffe-bundle string` | the PEM file of the trust domain's CA certificates (with --spiffe-trust-domain) |
| `--spiffe-cluster string` | the cluster of the SPIFFE workloads accepted, the \<cluster> of the ID's path (with --spiffe-trust-domain) |
| `--spiffe-trust-domain string` | the trust domain of the SPIFFE workload certificates accepted, in place of tokens |
| `--store-driver string` | the store of the wraps: dynamodb (linked) or socket (a driver beside this process) (required) |
| `--store-socket string` | the UNIX socket of the store driver (required with --store-driver socket) |
| `--tls-cert string` | the PEM file of the server certificate, with its chain; reloaded when it changes |
| `--tls-key string` | the PEM file of the server certificate's key |
| `--token-audience string` | the audience of this service, which a token must hold |
| `--token-issuer string` | the issuer of the projected ServiceAccount tokens (iss), as an exact string |
| `--token-jwks-bearer-file string` | a file whose token is sent as a bearer token with the fetch of the key set |
| `--token-jwks-ca string` | the PEM file of the CAs of the key set's server (default: the system's roots) |
| `--token-jwks-url string` | the https URL of the issuer's key set (default: the issuer's discovery document) |
| `--token-max-lifetime value` | the longest lifetime (exp - iat) of a token accepted (default 24h) |

### audit-seal open

**Comes with the next release.**

Opens one entry of a log, after it stored a record of who opens it and why ([the operator's commands](../../seal/README.md#the-operators-commands)).

| Flag | What it does |
|---|---|
| `--config value` | the settings file of the installation (required) |
| `--log value` | the log of the entry, PROJECT/audit/LOG or PROJECT/usage/LOG (required) |
| `--number value` | the number of the entry in its log, from 0 (required) |
| `--out value` | the new file the content is written to, mode 0600 (this or --terminal) |
| `--reason value` | why: fault, audit_question, data_subject_request, drill (required) |
| `--terminal` | show the content on the terminal |
| `--ticket value` | the id of the ticket (required) |

### audit-seal rewrap

**Comes with the next release.**

Wraps the data keys again for the recipients of the reviewed settings. Without `--yes` it only shows what would change ([the operator's commands](../../seal/README.md#the-operators-commands)).

| Flag | What it does |
|---|---|
| `--config value` | the settings file of the installation (required) |
| `--reason value` | why, with --yes: fault, audit_question, data_subject_request, drill |
| `--remove value` | the label of a recipient that is no longer in the configuration, whose wraps are removed (repeatable) |
| `--ticket value` | the id of the ticket, with --yes |
| `--yes` | make the changes; without it they are shown and nothing is done |

### audit-seal key-purposes

Prints, as JSON, the keys that a deployment makes for audit-seal: the wrapping key and the log key.

No flags.

### audit-seal wrapping-key

Prints the public half of the wrapping key (PEM) to standard output, and its label to standard error. It makes no key.

| Flag | What it does |
|---|---|
| `--key-dir string` | the state directory of the software key driver, mode 0700 (required with --key-driver software) |
| `--key-driver string` | the key driver of the wrapping key and the log key: software or awskms (required) |
| `--kms-alias-prefix string` | the prefix of the KMS aliases, alias/\<prefix>/\<purpose>; empty is the driver's default |
| `--kms-key value` | the KMS key of a purpose, PURPOSE=KEY (a key ID, key ARN or alias name), over its alias (repeatable) |

### audit-seal operator-catalogue

**Comes with the next release.**

Prints the catalogue of the project that takes the records of `open` and `rewrap`.

| Flag | What it does |
|---|---|
| `--release string` | the release the catalogue says it came from (default: the version of the program) |

### audit-seal version

Prints the version. `--version` does the same.

No flags.

## audit-config

audit-config checks the configuration documents. The [writer's page](../../writer/README.md#audit-config) says how.

### audit-config render

Checks a configuration document, and writes it when you ask for that.

| Flag | What it does |
|---|---|
| `--document` | --in is a plain document {kind, seq, payload}: check it and its payload, and write nothing |
| `--in string` | the payload as it was reviewed (a JSON file), or with --document the plain document (required) |
| `--kind string` | the kind of the document: AuditLog, AuditCatalogue, AuditWitnesses, Meter or AuditErasure (required) |
| `--out string` | write the plain document {kind, seq, payload} to this file, such as audit-log.json (with a payload) |
| `--previous string` | the plain document that this one replaces: its seq must be lower, and an AuditErasure must hold every line of it |
| `--project string` | the project an AuditLog must name, as the writer's --project |
| `--scope string` | the scope an AuditLog or an AuditErasure must name, as the host's --scope |
| `--seq value` | the seq the document will carry: a positive integer below 2^53 (required with a payload) |

### audit-config version

Prints the version. `--version` does the same.

No flags.
