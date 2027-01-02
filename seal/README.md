# seal

`audit-seal`, audit's host of atoom's [`seal` block](https://atoom.id/blocks/seal) ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). It links the block with a key driver and a store driver in its process and serves the seal port. The host holds keys and writes no log; the same binary has two [commands for an operator](#the-operators-commands), which are no service. One seal host serves one installation: the projects of one scope in one environment, each with its own writer ([0047](../docs/decisions/0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md)). The writer's process never holds a key that opens what it wrote ([0002](../docs/decisions/0002-pieces-and-holders.md), [0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md)).

It serves the seal port in one of two ways, exactly one:

- **On a UNIX socket**, on a board: beside each writer, as a process with its own uid. The caller's uid gives its role.
- **On atoom's network listener**, on Kubernetes ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)): a Deployment of its own for each installation, reached through a Service over TLS. The caller's ServiceAccount, proved by a projected token, gives its role ([On the network](#on-the-network)). With a list of issuers, the caller's canonical workload name, mapped from the issuer and the subject of its workload token, gives its role ([A list of issuers](#a-list-of-issuers), [0038](../docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)).

| Part | Where | State |
|---|---|---|
| The purposes, the roles and the rules | the Go module `github.com/truvity/audit/seal`, package `seal`, in this directory | Built |
| The binary `audit-seal` | [cmd/audit-seal](cmd/audit-seal/main.go) | Built, on the socket and on the network listener (B16), with one issuer or a list of issuers (atoom `socket` 0.18.0, `socket/jwks`). Released as an image, tarballs and packages ([packages and images](../docs/release.md#packages-and-images)) |
| The commands `audit-seal open` and `audit-seal rewrap` (record 0051) | [cmd/audit-seal](cmd/audit-seal/open.go) | Built, tested against local stand-ins and the software key driver; not yet run against a cloud key service |
| The chart on Kubernetes: the Deployments, the Service, the certificate, the NetworkPolicy | the installation's deployment repository | Planned ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md#what-the-installations-chart-holds-per-project)) |

## The purposes

audit declares three of the four purposes of [0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md#the-purposes-audit-declares) to the block:

| Purpose | Use | Key |
|---|---|---|
| `log` | `Sign`, `PublicKey` | ES256, in the key driver, the algorithm of sluis's `audit-log` key |
| `evidence` | `Seal`, `Open` | a data key per scope (the tenant), kept only wrapped in the store; envelope code 2, sluis's code for `evidence` |
| `pseudonym` | `Mac` | a data key per scope; the caller names the generation, the epoch `YYYYMM` |

`witness` comes with the witness (plan step 5). The key driver holds the wrapping key (`wrapping`, ECDH-P384) and the `log` key: `audit-seal key-purposes` prints that declaration.

## The rules

Each `--caller` gives an identity a role and a project: `UID=ROLE:PROJECT` on the socket, `sa:<namespace>/<name>=ROLE:PROJECT` on the network with one issuer, and `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>=ROLE:PROJECT` (a canonical workload name) with a list of issuers. The transport admits those identities and refuses every other with the reason `caller` before the message is read. The role and the project of the caller then decide each call, the same on both:

| Role | May | Makes a missing key |
|---|---|---|
| `writer` | `Sign` and `PublicKey` under `log`; `Seal` under `evidence`, in any scope | yes, for `Seal` |
| `emitter` | `Mac` under `pseudonym` | yes ([0024](../docs/decisions/0024-the-seal-host-of-audit-and-who-creates-a-pseudonym-key.md)) |

**A caller acts for its own project alone** ([0047](../docs/decisions/0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md)). The projects of an installation share its keys, so these checks keep them apart, and not the keys:

| Call | Allowed only when |
|---|---|
| `Seal` | the address is `[scope, tenant or "-", kind, "<project>/..."]` with the scope of `--scope`, the tenant whose key is asked for, and the caller's project |
| `Sign` | the first line of the text is an origin, `<host>/<scope>/<project>/<kind>/<log>`, of that scope and the caller's project |
| `Mac` | the label is the one that `--pseudonym-label` declares for the caller's project |

`PublicKey` names no project, because the log key is the installation's. A project has at most one writer.

**The keys of a tenant that left stay erased** ([0048](../docs/decisions/0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)). The installation's `AuditErasure` document lists such tenants ([config kinds](../docs/reference/config-kinds.md#auditerasure)). A `Seal` or a `Mac` under a listed key is refused with `permission_denied`, reason `erased`. No key is opened or made for it, also when an old backup has put its wraps back into the store. A caller hears `erased` only for a call that its role and project allow.

Every other call is refused (`permission_denied`, reason `rule`): the writer's `Open` above all, and `Rotate`, `Erase`, `Rewrap` and `MarkCompromised` for every role. An operator who needs one entry opened, or data keys wrapped again, uses [the operator's commands](#the-operators-commands), not the running host. `Capabilities` names the purposes only and answers every admitted caller.

Some uids are refused at the start, for any role: `0` (root), `65534` (the overflow uid), and audit-seal's own uid, whose process could otherwise read the keys audit-seal holds or trace it ([0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md), [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). The ServiceAccounts refused on the network are in [On the network](#on-the-network).

### The limits of a caller

One broken product must not stop the others, so each caller has two limits:

| Flag | Default | Over it |
|---|---|---|
| `--caller-calls-per-second` | 1000 | a call waits for its turn, at most one second. One that would wait longer is refused before its message is read: `resource_exhausted`, reason `calls`. The writer tries again, as after any failed call |
| `--caller-new-keys-per-hour` | 1000 | a call that needs a data key which does not exist yet is refused: `permission_denied`, reason `create`. Calls under the keys that exist go on |

They are counted in each process: two replicas allow twice as much, and a restart begins again. When two callers need the same missing key at once, the key counts for the one that asked first. The defaults are guesses, to be measured on the first deployment. A log line names a caller over its rate, at most once in ten seconds.

Planned: the indexer and the reader may `Open` under `evidence` when they move here (plan step 3), by the grant of [0013](../docs/decisions/0013-access.md). Until then the roles `indexer` and `reader` cannot be given to a caller.

## Run it

```text
audit-seal serve --socket PATH [--socket-gid GID] [--socket-mode MODE] --caller UID=ROLE:PROJECT [--caller UID=ROLE:PROJECT]...
               | --listen ADDR --tls-cert FILE --tls-key FILE --token-audience audit-seal.<installation> [--health-listen ADDR]
                 ( --token-issuer URL
                   [--token-jwks-url URL] [--token-jwks-ca FILE] [--token-jwks-bearer-file FILE] [--token-max-lifetime 24h]
                   --self sa:<namespace>/<name>
                   --caller sa:<namespace>/<name>=ROLE:PROJECT [--caller sa:<namespace>/<name>=ROLE:PROJECT]...
                 | --issuer name=LABEL,iss=ISSUER,alg=ALG[,key=value]... [--issuer ...]...
                   --issuer-subject LABEL:SUBJECT=CANONICAL [--issuer-subject ...]...
                   --self CANONICAL
                   --caller CANONICAL=ROLE:PROJECT [--caller CANONICAL=ROLE:PROJECT]... )
                 --installation NAME --scope SCOPE [--pseudonym-label PROJECT=LABEL]...
                 [--caller-calls-per-second N] [--caller-new-keys-per-hour N]
                 --config-dir DIR | --source-appconfig APP/ENV
                 --key-driver software --key-dir DIR
               | --key-driver awskms [--kms-alias-prefix PREFIX] [--kms-key PURPOSE=KEY]...
                 --store-driver dynamodb --dynamodb-table NAME
               | --store-driver socket --store-socket PATH
                 --recovery-key FILE [--recovery-key FILE]... | --no-recovery-key
audit-seal open --config FILE --log PROJECT/audit|usage/LOG --number N --reason REASON --ticket ID --out FILE | --terminal
audit-seal rewrap --config FILE [--remove LABEL]... [--yes --reason REASON --ticket ID]
audit-seal operator-catalogue [--release X.Y.Z]
audit-seal key-purposes
audit-seal wrapping-key --key-driver software --key-dir DIR
                      | --key-driver awskms [--kms-alias-prefix PREFIX] [--kms-key PURPOSE=KEY]...
audit-seal version
```

- **Flags only.** No environment variable carries a setting ([0016](../docs/decisions/0016-distribution-and-the-lambda-shape.md), [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#how-it-runs)). The AWS drivers take their region and credentials from the AWS SDK's own chain, which is the workload identity of the host.
- **`--installation`** names the installation in every wrap's key derivation. It says the environment and the scope, such as `prod-example`, and every replica of the seal host names the same. Where installations share a wrapping key, no two may have one name, so that a wrap of one does not open in another's store ([0032](../docs/decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). It is fixed before the first wrap: a seal host that names another value cannot open the wraps it made. On the network it is also in the audience of the tokens, so it is written like a project's name: lower-case letters, digits, `-`, `_` and `.`.
- **`--scope`** is the scope that the installation serves, as the `AuditLog` documents of its projects name it. Every address and every origin must name it.
- **`--pseudonym-label PROJECT=LABEL`** declares the domain label of a project's pseudonyms, as its emitter is configured ([0018](../docs/decisions/0018-the-pseudonym-domain-label-is-the-products.md)). It is required for each project with an emitter, and refused for one without. No two projects have the same label.
- **`--config-dir` or `--source-appconfig`**, exactly one, is where the `AuditErasure` document is read: `audit-erasure.json` in a directory, or the profile `audit-erasure` of an AppConfig application and environment, which the cloud role of the seal host must be allowed to read. audit-seal does not start without a valid one of its own scope; while nobody has left, the document lists no tenant. It follows the source while it runs. A document that is refused, or a source that does not answer, leaves the list in force, with an error in the log.
- **The key driver** is atoom's `key/awskms` or `key/software`, linked in the process. `key/awskms` never makes a key: the deployment makes the wrapping key (ECC_NIST_P384, key agreement) and the log key (ECC_NIST_P256, sign), found by `alias/<prefix>/<purpose>` or named by `--kms-key`. The two replicas of an installation use the same KMS keys, so each opens the wraps the other made. With `key/software` each replica has its own wrapping key, and one cannot open the wraps of the other.
- **One wrapping key for each cloud environment** ([0032](../docs/decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). The seal hosts of the installations in an environment may name the same KMS key with `--kms-key wrapping=<key>`; the `log` key is the installation's (`--kms-key log=<key>`, or its alias). Each installation keeps its own store of wraps, which only its seal host may read. The KMS key's purpose is `wrapping`: `--kms-key evidence=<key>` is refused, because an `evidence` key is a data key in the store of wraps.
- **Every wrap is a proven wrap** (atoom's [proven wraps](https://atoom.id/blocks/seal)): it says which seal host's wrapping key made it, and one that names no key this host trusts does not open. A person who can write to the store, and nothing else, cannot plant a data key of their own there. No flag chooses the older form, and a wrap of the older form is never opened. An open of a data key asks the key driver for two key agreements, under the same right as before.
- **The memory is protected before a key is opened** (atoom's `common/harden`): no core file, no reading by another process of the same user, no debug page, no swap. `serve` does not start when a step fails, and no flag skips one. In a container without the right to lock memory it starts when the node has no swap, or when the pod's cgroup allows none, and it stops itself if that changes. The start line names the path (`memory_path`: `mlocked`, `no-swap` or `cgroup-no-swap`). On a development machine with swap, start it with an unlimited locked memory (`ulimit -l unlimited`, or `LimitMEMLOCK=infinity` in a systemd unit).
- **The store of the wraps** is atoom's `store/dynamodb`, linked in the process, or a driver on a socket beside it, such as `store/rqlite`. **A store that does not declare strict durability is refused at the start,** `store/memory` included: a lost wrap is a record that never opens again. Over DynamoDB the rights of the role are those that atoom's [`store/dynamodb`](https://atoom.id/store/dynamodb) names, `dynamodb:ConditionCheckItem` among them.
- **The socket** has mode 0600 by default. A writer in another container reaches it through a shared directory and a group: `--socket-gid` gives the socket its group and the mode 0660. A mode with a permission for every user is refused.

### Where the sockets sit

audit-seal's own socket and the store driver's socket (`--store-socket`) must sit in directories that the writer's container, and every other caller, can reach but cannot write to: owned by audit-seal's uid (or the store driver's), with the callers' group given read and search only. A caller that can write the directory can replace a socket. In the store's directory it would plant a fake store and see every wrap audit-seal writes; in audit-seal's it would serve the seal port itself, and an emitter would take its pseudonyms from it. In a pod, give audit-seal and the store driver a volume of their own for their sockets, and mount it read-only in the writer's container.

The first deployment uses `key/awskms` and `store/dynamodb` ([C5](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#c5-keys-and-wraps-of-the-first-deployment)).

## The operator's commands

`audit-seal open` opens one entry of a log. `audit-seal rewrap` wraps the data keys again for the recipients of the reviewed settings (record 0051). A person starts each and it ends; neither serves anything, and the running seal host refuses `Open` and `Rewrap` to everybody, as before. Each links the seal block in its own process and runs under a role of its own. Steps: [open an entry](../docs/runbooks/open-an-entry.md), [wrap data keys again](../docs/runbooks/rewrap-data-keys.md).

### Two roles

| | `open` | `rewrap` |
|---|---|---|
| The wrapping key | use (`kms:DescribeKey`, `kms:GetPublicKey`, `kms:DeriveSharedSecret`) | the same |
| The store of wraps | read | read and write; over DynamoDB with `dynamodb:ConditionCheckItem` |
| The log's bucket | read | none |
| The erasure list (AppConfig or a directory) | read | read |
| The operator log's queue | send | send |
| The seal host | an `emitter` of the operator project | the same |
| Signing with the `log` key, writing the bucket | none | none |

The installation makes the roles, gives them for an hour at most, and gives them to few people. **Whoever holds one of them can also use the key service without the command.** The command is the way that leaves a record; what catches the other way is the installation's work:

- **An alert at once on every use** of either role, sent to people who do not hold it.
- **A comparison every day** of the key service's log of `DeriveSharedSecret` with the records of the operator log: each use of the wrapping key by an operator's role has a record of the same person and time. A job under the role that watches the keys runs it. audit builds neither.

A disaster in which the wrapping key or these roles cannot be used is the case of the [recovery key](#recovery-keys).

### The records

Before a key is opened, the command stores a record of who, what and why, with the emitter's required call; if the queue does not take it durably, nothing is opened. A second record says the outcome (`opened`, `rewrapped`, `refused`, `failed`). The records are class 6003, product `audit`, component `audit-seal`, actions `operator.open`, `operator.open.result`, `operator.rewrap`, `operator.rewrap.result`. They hold no content and no free text.

- **Who** is not typed into the command: no flag, setting or environment variable of audit's names the person. It is the session name of the assumed role that STS names for the credentials in use, and the account of the process does not enter into it. A session's name is given when the role is taken, so **the role's trust policy must force it to be the person's sign-in name** (`sts:RoleSessionName`), or a holder can choose it. The record holds a pseudonym of the person, made by the seal host.
- **Which entry.** The record of the outcome of `open` holds the id (`uid`) of the record that was at the number, beside the log and the number of the first record.
- **What the outcome says.** `opened` means that the content was opened in the command's process. It carries the status code `output` if writing it out then failed. **A first record with no second one is read as `opened`**: the command may have been killed, or the queue may have stopped taking records, after the content was open. `rewrapped` is said only when every change was made and no wrap of a recipient named for removal is left; otherwise the outcome is `failed`, with a code, and the numbers of wraps written, removed and left.
- **Why** is `--reason`, one of `fault`, `audit_question`, `data_subject_request`, `drill`, and `--ticket`, the id of a ticket (`1234` or `OPS-1234`).
- **Where.** They go to a log of their own: an operator project of the installation, **named `audit`**, because a writer takes only the records of the product its project is named after. It has its own `AuditLog`, and its `AuditCatalogue` payload is what `audit-seal operator-catalogue` prints (`--release` must be the release of the command). Use a real queue, not a spool on the operator's machine.

### What a command does not take

- **`key_driver: software`** is refused by both commands, also by `rewrap` without `--yes`. Its keys are files of the seal host's own account, so a command that read them would run as that account, and could not name the person who runs it. What an installation without a key service lacks for these commands is a key driver on a socket.
- **A service endpoint** from the environment (`AWS_ENDPOINT_URL` and its per-service forms) or from a profile: every call to STS, SQS, KMS, DynamoDB, S3 and AppConfig goes where the SDK sends it for the region.
- **A custom CA bundle** (`AWS_CA_BUNDLE`, or `ca_bundle` in a profile) and **`SSL_CERT_FILE` or `SSL_CERT_DIR`**: the command refuses to start; unset them for it. `HTTPS_PROXY` is taken.
- **A private endpoint** works where the normal host names of the service resolve to it; there is no setting for any other.

### What `rewrap` counts

It shows, for each recipient by label, the wraps to write and to remove, and apart from them:

- **Wraps that stay** of a recipient named with `--remove`: of keys of erased tenants, which are left alone (a number alone, no tenant is named); of keys that the installation's wrapping key cannot open; and wraps of the first form of a key that has no wrap of that form for the installation's wrapping key. While any stays, the command ends non-zero and does not say that the recipient is gone.
- **Bad wraps** of a listed recipient: an item that is not a wrap of its data key (it does not decode, or its purpose, generation, recipient, maker or ephemeral key is not what it must be). While there are any, `--remove` is refused and the command ends non-zero. **A well-formed false wrap is found only with the recipient's private key**, in a restore with that key that is tried.

`--remove` is refused with `no_recovery_key`.

**An own wrap of the first form that does not open fails the pass.** Before the block removes a recipient's wraps of a data key, it opens the installation's own wrap of the same form. Where the own wrap of the first form does not open, that key keeps its wraps of that form, the other keys are done, and `rewrap` ends non-zero with `unavailable: wrap`; the command's log has a line with the action `wrap.untrusted`, which gives the purpose and the generation and no tenant. It does so at every run with `--remove` until the cause is put right or that item is taken out of the store.

### The settings file

`--config FILE` is one JSON object that the installation delivers and reviews with the seal host's flags; a member that the command does not know is refused. No flag names a recipient key.

**The machine's administrator installs the file.** The command reads the settings file, the recovery key files and the erasure list of `config_dir` only if each is a regular file (for `config_dir`, a directory) owned by root that neither its group nor others may write, in a directory of the same kind; a link in place of a file or of that directory is refused. 

This check guards against a wrong or a foreign file, not against the person who runs the command, who could run a program of their own with the same role; the role and the key service's log are the limit ([record 0051](../docs/decisions/0051-an-operator-opens-one-entry-or-wraps-the-keys-again-with-a-command-of-its-own.md)). Neither command starts in a user namespace, where a person's own files can count as root's.

Install the settings below directories that root alone may write, and leave no old copies there.

```json
{
  "installation": "prod-example",
  "scope": "example",
  "key_driver": "awskms",
  "kms_alias_prefix": "example/audit",
  "store_driver": "dynamodb",
  "dynamodb_table": "example-audit-wraps",
  "recovery_keys": ["/etc/audit/recovery.pem"],
  "source_appconfig": "audit/prod",
  "seal_host": {"address": "audit-seal.example.internal:8443", "ca_file": "/etc/audit/ca.pem", "token_file": "/run/audit/token"},
  "pseudonym_label": "example-operators",
  "operator_log": {"sqs_queue_url": "https://sqs.eu-west-1.amazonaws.com/000000000000/example-audit-ops.fifo"},
  "logs": {"billing": {"s3_bucket": "example-audit-billing"}}
}
```

The other members: `key_dir` (software driver), `kms_wrapping_key`, `store_socket` with `store_driver: socket`, `no_recovery_key` in place of `recovery_keys`, `config_dir` in place of `source_appconfig`, `seal_host.socket` or `seal_host.server_name`, `operator_log.socket`, and for a log's place `s3_prefix`, `s3_path_style` or `blob_socket`.

The seal host knows the operator command as a caller: `--caller ID=emitter:audit` and `--pseudonym-label audit=LABEL`, where `ID` is a uid on the socket, or the identity of the token in `token_file` on the network.

## Recovery keys

Every entry is sealed under a data key, and the store holds that key only wrapped. Without a recovery key it is wrapped for the host's wrapping key alone: if that key is lost, no entry opens again ([0045](../docs/decisions/0045-every-data-key-has-a-recovery-key.md)).

- **`--recovery-key FILE`**, repeatable, is the public half of a P-384 key as SPKI PEM: one `PUBLIC KEY` block and nothing else. Every data key that the host makes is wrapped for its own wrapping key and for each of these, and the private half of any one of them opens those wraps alone. Give at most 8: each one is one more key agreement for each data key that is made, inside the fixed time the block gives that, and each must be guarded as strictly as the wrapping key, which nobody can do for many. Sealing and opening cost the same.
- **A person makes the recovery key, outside audit.** audit never makes it and never holds its private half. It is given in the reviewed configuration of the host, never from the store of wraps, and it is guarded as strictly as the wrapping key: each listed key is also trusted to make data keys.
- **Refused at the start**, with a message that names the file and no more of a key than its fingerprint: a file that cannot be read; a file that holds a private key; anything but one SPKI PEM block; a key that is not an EC key on P-384; the same key twice; the host's own wrapping key; more than 8.
- **`--recovery-key` or `--no-recovery-key`.** `serve` needs one or more `--recovery-key`, or an explicit `--no-recovery-key`, and refuses neither and both as wrong flags (exit status 2). `--no-recovery-key` is for a test installation whose records may be thrown away. A production host has at least one recovery key before its first record.
- **The log.** A host started with `--no-recovery-key` warns at every start. A host with recovery keys names each one by its fingerprint, the block's recipient label ([log lines](../docs/reference/telemetry-and-alerts.md#log-lines-of-audit-seal)). Planned: a metric.
- **A data key made before the setting does not get it**, and neither does what is sealed under it later: an `evidence` key lives until it is rotated, a `pseudonym` key for its month. Give the recovery key before the first record, or wrap the older data keys again with [`audit-seal rewrap`](#the-operators-commands). A recovery key that is taken off the list stays in the wraps that were made for it, until `rewrap --remove` names it.
- **Every replica of an installation names the same recovery keys**, or a data key has the recovery keys of the replica that made it.
- **The backup** is the wraps and the public half of the wrapping key that made them, outside the account or the machine of the seal host. `audit-seal wrapping-key` prints that public half as SPKI PEM to stdout, and its recipient label to stderr. It takes the key driver's flags of `serve` and makes no key:

  ```text
  audit-seal wrapping-key --key-driver awskms --kms-alias-prefix example/audit > wrapping-key.pem
  ```

  Planned: the way to take the wraps out and bring them back, the test of a restore of an installation, and its runbook.

## On the network

`--listen ADDR` serves the seal port on atoom's network listener (B16, `socket.ServeTLS`), in place of `--socket` ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). The flags of the listener and of the token are atoom's (`socket.TLSFlags`). This section is the seal host with one issuer, `--token-issuer`; [A list of issuers](#a-list-of-issuers) replaces the issuer, the callers and `--self`, and keeps the rest.

- **TLS only, 1.3.** `--tls-cert` and `--tls-key` are the server certificate for the Service's name, from the cluster's issuer (cert-manager). atoom reads them again every 30 seconds and after a failed handshake, so a renewal needs no restart. Callers present no certificate. The `--spiffe-*` flags of atoom are refused.
- **A projected ServiceAccount token on every call.** atoom's `satoken` verifies it against the cluster's key set before the message is read: the issuer (`--token-issuer`, an exact string), the audience and the expiry. The key set comes from the issuer's discovery document, or from `--token-jwks-url` with its CA (`--token-jwks-ca`) and, for the API server's own key set, the pod's own token (`--token-jwks-bearer-file`).
- **One audience for each installation.** `--token-audience` must be `audit-seal.<installation>`, such as `audit-seal.prod-example`, with the name of `--installation`. A token minted for another installation's seal host, or for a cloud audience, is refused before the callers are read.
- **The callers are ServiceAccounts**, `--caller sa:<namespace>/<name>=ROLE:PROJECT`. A uid is refused here, as a ServiceAccount is on the socket.
- **Refused at the start:**
  - a role for audit-seal's own ServiceAccount, named by `--self sa:<namespace>/<name>` (required). It holds the cloud role of the keys;
  - a role for a namespace's `default` ServiceAccount;
  - a wildcard, or a name Kubernetes would not take;
  - no writer, or two writers of one project.
- **How a call is refused.** A token that is missing or does not verify: `unauthenticated`, reason `token`. While audit-seal holds no key set recent enough: `unavailable`, reason `keys`, so the caller retries. A verified ServiceAccount with no role: `permission_denied`, reason `caller`. A call that the role may not make, or that is for another project: `permission_denied`, reason `rule`. The token is never logged; a refusal logs the ServiceAccount when the token verified.
- **The health port.** `--health-listen ADDR` serves plain HTTP for the kubelet: `GET /livez` answers 200 while the process runs, `GET /readyz` answers 200 once the key set is in and 503 before. It names no caller and no key.
- **The rules and the keys do not change.** The rules are the same as on the socket. The replicas of an installation share its KMS keys and its strict store of wraps; more than one replica needs `key/awskms`.
- **The limits of a connection** (connections not yet accepted, streams, slow answers) are the defaults of atoom's socket; audit-seal has no flag for them. Every call of the seal port is a single request and answer.
- **What stands in front.** A NetworkPolicy admits only the allowed callers' pods to the TLS port. It is the first wall; the token is the second. The chart that holds it is planned.

### A list of issuers

With `--issuer`, in place of `--token-issuer`, the seal host accepts workload tokens from a configured list of issuers ([0038](../docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)): the cluster's own projected ServiceAccount tokens, and the tokens a cloud issues to a workload outside the cluster, for the seal host's audience. atoom's remote-JWKS verifier (`socket/jwks`) checks them; audit builds no copy of it. The list comes as flags, generated from the platform's catalogue of service calls; the seal host reads no catalogue and no file.

- **`--issuer`**, repeatable, is one entry: comma-separated `key=value` pairs. A value holds no comma.

  | Key | Value | Default |
  |---|---|---|
  | `name` | the entry's label, which `--issuer-subject` names: a lower-case letter, then lower-case letters, digits and `-` | required |
  | `iss` | the issuer, compared with the token's `iss` as an exact string | required |
  | `alg` | an algorithm the issuer signs with: `RS256`, `ES256` or `ES384`. Repeat the key for several. `none` and the symmetric algorithms are refused | required, no default ([0038, choice 1](../docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md#1-the-algorithms-accepted-for-each-issuer)) |
  | `max-lifetime` | the longest `exp - iat` accepted, the entry's cap, at most `1h` | `300s`; the cluster's own issuer is given `600s` |
  | `skew` | the clock skew allowed on `exp`, `iat` and `nbf`, above 0 and at most `5m`. A skew of 0 cannot be written, and `1s` already means none, because `iat` and `exp` are whole seconds | `60s` |
  | `typ` | a `typ` header the tokens may carry: `none` (no header), `JWT` or `at+jwt`. Repeat the key for several | `none` and `JWT` |
  | `jwks-url` | the https URL of the key set | the issuer's discovery document, `<iss>/.well-known/openid-configuration`, and `iss` is then an https URL |
  | `jwks-ca` | the PEM file of the CAs the key endpoint is checked against, read at each fetch | the system's roots |
  | `jwks-bearer-file` | a file whose content is sent as a bearer token with each fetch: the pod's own token, for the API server's key set | none |
  | `allow-private` | `true` lets the key endpoint be on a loopback, private or shared address: the cluster's own API server. Link-local addresses stay refused | `false` |

  A name, an issuer or a `jwks-url` given twice, a `max-lifetime` above `1h`, an unknown key, and a key given twice (but `alg` and `typ`) are refused at the start.
- **`--issuer-subject LABEL:SUBJECT=CANONICAL`**, repeatable, is a caller an issuer vouches for: the token's `sub`, as an exact string, mapped to the canonical workload name `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>`. The subject is what lies between the first `:` and the last `=`, so it may hold `:` and `=`. The identity is the issuer and the subject: the same subject from two issuers is two identities. The canonical name is checked by the emitter's rule (`emitter.CanonicalWorkloadName`). A subject of the Kubernetes form `system:serviceaccount:<namespace>:<name>` must map to a canonical name of that same namespace and ServiceAccount, and `<name>` may not be `default`, so that the refusals of the `default` account and of `--self` bind to the token's identity and not to a label; a subject of that prefix with other than two non-empty parts is refused. The Kubernetes subjects of one issuer must all map to canonical names of one trust domain and one cluster, the first one given saying which, since an issuer signs for the pods of one cluster; two issuers may map to two clusters. A Kubernetes subject that maps to the namespace and ServiceAccount of `--self` is refused in any cluster, since no seal host calls another. Any other subject, such as a cloud's opaque one, is taken as it is.
- **The callers are canonical names**, `--caller CANONICAL=ROLE:PROJECT`, and `--self` is audit-seal's own canonical name. The refusals of [On the network](#on-the-network) hold for them: no role for `--self`, none for a name whose ServiceAccount is `default`, no wildcard, at least one writer, and at most one for each project, whichever issuer vouches for it. A uid or `sa:` caller beside them is refused.
- **The list and the callers are one set of names.** Refused at the start: a subject of an issuer the list does not name, an issuer with no subject, a subject whose name has no role, a caller that no subject maps to, and two names of one issuer that differ only in the trust domain. The flags of the one issuer (`--token-issuer`, `--token-jwks-*`, `--token-max-lifetime`) are refused beside `--issuer`; each entry names its own.
- **One audience for every issuer.** `--token-audience audit-seal.<installation>` stays the only audience, and a token's `aud` must be exactly that one value, whatever its issuer. A token with a cloud's own audience (`sts.amazonaws.com`, `pods.eks.amazonaws.com`) is refused.
- **What a token must pass** is atoom's ([`socket/jwks`](https://github.com/truvity/atoom/blob/master/socket/docs/jwks.md#what-a-refusal-is)), under the entry's algorithms, `typ`, cap and skew and the one audience. Then the issuer and the subject must be an `--issuer-subject`.
- **How a call is refused.** A token that is missing or fails a check: `unauthenticated`, reason `token`, and atoom's fixed word (`issuer`, `audience`, `lifetime`, `expired`, `signature`, `algorithm`, ...) in the log, never the token. A token that verified but whose subject its issuer does not list: `permission_denied`, reason `caller`; the issuer and the subject are logged. While the token's issuer has no key set recent enough: `unavailable`, reason `keys`. A call the role may not make: `permission_denied`, reason `rule`.
- **Each issuer has its own key set,** fetched in the background from the start and refreshed, with a floor on the fetches an unknown `kid` causes and the last good set kept for a while when the fetches fail, by atoom's rules and defaults ([the key sets and the fetch](https://atoom.id)). With no recent set the issuer's callers get `keys`: the host fails closed. One issuer's outage stops only its own callers, so `/readyz` answers 200 while at least one issuer that vouches for a writer has its key set (any one of them, when several do), and 503 while none has: an outage of an issuer of emitters alone does not take the seal host out of its Service, and an outage of every writer's issuer does.
- **The logs name the caller** by its canonical name and the issuer that verified it.
- Open: whether `typ` should be required in each entry, as `alg` is, rather than defaulting to `none` and `JWT`. Record 0038 does not say.
- Open: record 0038's proposed key-set bounds (a refresh each hour, an unknown `kid` once a minute, a 5 s timeout) are to be measured; the seal host uses atoom's defaults until then.

## Tests

`go test ./...` in this directory, or `just go-test` at the root. They never reach AWS or a cluster.

- A table of every role, every call of the block and every purpose, decided by the rules; and for each call the addresses, origins and labels of the caller's own project and of others.
- The limits: a caller that makes too many calls or keys is refused, and another caller goes on.
- A tenant on the list of the erased, with its wraps still in the store: no seal and no pseudonym, and no new key. A longer list is taken while the host serves, a shorter one is not, and a host with no list, or the list of another scope, does not start.
- A store that declares lossy durability, or none, refused at the start.
- Recovery keys: with one recovery key alone and the host's public wrapping key, a second block opens from a copy of the store what was sealed since the key was given, with the same pseudonym, and nothing older; each refusal at the start; the log with and without one; an untrusted wrap is refused and the store stays as it is; `wrapping-key` makes no key.
- A host whose memory cannot be protected, refused before a key is made; and swap that appears later ends the serving.
- End to end over real UNIX sockets, with `key/software` and a strict in-memory store served beside it: the writer signs, seals in a tenant's scope and its own, and is refused `Open`; an emitter hashes and is refused the rest; a uid with no role is refused at the socket; and what the writer sealed opens under the same keys and wraps.
- End to end on the network listener, with atoom's `sockettest`: a TEST ONLY CA and a fake issuer of projected tokens. The writer signs and seals over TLS with its token and is refused `Open`; an emitter of another namespace hashes; a ServiceAccount with no role, a `default` one and the seal host's own are refused with the reason `caller`; a token of another installation's audience, of a cloud audience, of another issuer, expired, signed by an unknown key, or none, is refused with the reason `token`; a client that expects another server name refuses the certificate. Without a key set, `/readyz` answers 503 and a call `unavailable`. One seal host serves the writers and the emitters of two projects: each seals, signs and hashes for its own, and is refused for the other's.
- The refusals at the start: neither or both of `--socket` and `--listen`, an audience that is not `audit-seal.<installation>` of this installation, `--self` missing or given a role, a `default` ServiceAccount, a wildcard, no writer, two writers of one project, a caller with no project, an emitter's project with no label, a uid on the network and a ServiceAccount on the socket.
- A list of issuers, with two fake issuers of atoom's `sockettest` on the loopback (a cluster's, RS256 and ES256 with a cap of 600 s; a cloud's, ES256 with the default 300 s) and a third on no list. The verifier alone, and end to end over TLS: each issuer's token is accepted and its subject maps to its canonical name; a verified subject its issuer does not list is refused with the reason `caller`; another installation's audience, a cloud's audience, a second audience, an issuer not on the list, a token longer than its issuer's cap, expired or not yet valid, a bad signature, an unknown key, an algorithm the entry does not list and an ID token are refused with the reason `token`. While one issuer's key set is down its callers get `unavailable` and the other's are served, and the host stays ready. The flags: each refusal of `--issuer`, `--issuer-subject` and the canonical callers at the start.
