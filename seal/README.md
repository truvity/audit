# seal

`audit-seal`, audit's host of atoom's [`seal` block](https://github.com/truvity/atoom/blob/master/blocks/seal/docs/seal-block.md) ([0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). It links the block with a key driver and a store driver in its process and serves the seal port. It holds keys and writes no log. The writer's process never holds a key that opens what it wrote ([0002](../docs/decisions/0002-pieces-and-holders.md), [0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md)).

It serves the seal port in one of two ways, exactly one:

- **On a UNIX socket**, on a board: beside each writer, as a process with its own uid. The caller's uid gives its role.
- **On atoom's network listener**, on Kubernetes ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)): a Deployment of its own per project, reached through a Service over TLS. The caller's ServiceAccount, proved by a projected token, gives its role ([On the network](#on-the-network)).

| Part | Where | State |
|---|---|---|
| The purposes, the roles and the rules | the Go module `github.com/truvity/audit/seal`, package `seal`, in this directory | Built |
| The binary `audit-seal` | [cmd/audit-seal](cmd/audit-seal/main.go) | Built, on the socket and on the network listener (atoom 0.13.0, B16). Released as an image, tarballs and packages ([packages and images](../docs/release.md#packages-and-images)) |
| The chart of a project on Kubernetes: two Deployments, the Service, the certificate, the NetworkPolicy | the installation's deployment repository | Planned ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md#what-the-installations-chart-holds-per-project)) |

## The purposes

audit declares three of the four purposes of [0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md#the-purposes-audit-declares) to the block:

| Purpose | Use | Key |
|---|---|---|
| `log` | `Sign`, `PublicKey` | ES256, in the key driver, the algorithm of sluis's `audit-log` key |
| `evidence` | `Seal`, `Open` | a data key per scope (the tenant), kept only wrapped in the store; envelope code 2, sluis's code for `evidence` |
| `pseudonym` | `Mac` | a data key per scope; the caller names the generation, the epoch `YYYYMM` |

`witness` comes with the witness (plan step 5). The key driver holds the wrapping key (`wrapping`, ECDH-P384) and the `log` key: `audit-seal key-purposes` prints that declaration.

## The rules

Each `--caller` gives an identity a role: `UID=ROLE` on the socket, `sa:<namespace>/<name>=ROLE` on the network. The transport admits those identities and refuses every other with the reason `caller` before the message is read. The role of the caller's identity then decides each call, the same on both:

| Role | May | Makes a missing key |
|---|---|---|
| `writer` | `Sign` and `PublicKey` under `log`; `Seal` under `evidence`, in any scope | yes, for `Seal` |
| `emitter` | `Mac` under `pseudonym` | yes ([0024](../docs/decisions/0024-the-seal-host-of-audit-and-who-creates-a-pseudonym-key.md)) |

Every other call is refused (`permission_denied`, reason `rule`): the writer's `Open` above all, and `Rotate`, `Erase`, `Rewrap` and `MarkCompromised` for every role. `Capabilities` names the purposes only and answers every admitted caller.

Some uids are refused at the start, for any role: `0` (root), `65534` (the overflow uid), and audit-seal's own uid, whose process could otherwise read the keys audit-seal holds or trace it ([0011](../docs/decisions/0011-evidence-encryption-and-pseudonyms.md), [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host)). The ServiceAccounts refused on the network are in [On the network](#on-the-network).

Planned: the indexer and the reader may `Open` under `evidence` when they move here (plan step 3), by the grant of [0013](../docs/decisions/0013-access.md). Until then the roles `indexer` and `reader` cannot be given to a uid.

## Run it

```text
audit-seal serve --socket PATH [--socket-gid GID] [--socket-mode MODE] --caller UID=ROLE [--caller UID=ROLE]...
               | --listen ADDR --tls-cert FILE --tls-key FILE
                 --token-issuer URL --token-audience audit-seal.<project>
                 [--token-jwks-url URL] [--token-jwks-ca FILE] [--token-jwks-bearer-file FILE] [--token-max-lifetime 24h]
                 --self sa:<namespace>/<name> [--health-listen ADDR]
                 --caller sa:<namespace>/<name>=ROLE [--caller sa:<namespace>/<name>=ROLE]...
                 --installation NAME
                 --key-driver software --key-dir DIR
               | --key-driver awskms [--kms-alias-prefix PREFIX] [--kms-key PURPOSE=KEY]...
                 --store-driver dynamodb --dynamodb-table NAME
               | --store-driver socket --store-socket PATH
audit-seal key-purposes
audit-seal version
```

- **Flags only.** No environment variable carries a setting ([0016](../docs/decisions/0016-distribution-and-the-lambda-shape.md), [0020](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#how-it-runs)). The AWS drivers take their region and credentials from the AWS SDK's own chain, which is the workload identity of the host.
- **`--installation`** names the installation in every wrap's key derivation. Every seal host of one project names the same. Where projects share a wrapping key, the value is unique to the project in its environment, such as `<environment>/<project>`, so that a wrap of one project does not open in another's store ([0032](../docs/decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). It is fixed before the first wrap: a seal host that names another value cannot open the wraps it made.
- **The key driver** is atoom's `key/awskms` or `key/software`, linked in the process. `key/awskms` never makes a key: the deployment makes the wrapping key (ECC_NIST_P384, key agreement) and the log key (ECC_NIST_P256, sign), found by `alias/<prefix>/<purpose>` or named by `--kms-key`. The two replicas of a project use the same KMS keys, so each opens the wraps the other made. With `key/software` each replica has its own wrapping key, and one cannot open the wraps of the other.
- **One wrapping key for each cloud environment** ([0032](../docs/decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). Every project's seal hosts in an environment name the same KMS key with `--kms-key wrapping=<key>`; the `log` key stays the project's (`--kms-key log=<key>`, or its alias). Each project keeps its own store of wraps, which only its seal host may read. The KMS key's purpose is `wrapping`: `--kms-key evidence=<key>` is refused, because an `evidence` key is a data key in the store of wraps.
- **The store of the wraps** is atoom's `store/dynamodb`, linked in the process, or a driver on a socket beside it, such as `store/rqlite`. **A store that does not declare strict durability is refused at the start,** `store/memory` included: a lost wrap is a record that never opens again.
- **The socket** has mode 0600 by default. A writer in another container reaches it through a shared directory and a group: `--socket-gid` gives the socket its group and the mode 0660. A mode with a permission for every user is refused.

### Where the sockets sit

audit-seal's own socket and the store driver's socket (`--store-socket`) must sit in directories that the writer's container, and every other caller, can reach but cannot write to: owned by audit-seal's uid (or the store driver's), with the callers' group given read and search only. A caller that can write the directory can replace a socket. In the store's directory it would plant a fake store and see every wrap audit-seal writes; in audit-seal's it would serve the seal port itself, and an emitter would take its pseudonyms from it. In a pod, give audit-seal and the store driver a volume of their own for their sockets, and mount it read-only in the writer's container.

The first deployment uses `key/awskms` and `store/dynamodb` ([C5](../docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#c5-keys-and-wraps-of-the-first-deployment)).

## On the network

`--listen ADDR` serves the seal port on atoom's network listener (B16, `socket.ServeTLS`), in place of `--socket` ([0031](../docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). The flags of the listener and of the token are atoom's (`socket.TLSFlags`).

- **TLS only, 1.3.** `--tls-cert` and `--tls-key` are the server certificate for the Service's name, from the cluster's issuer (cert-manager). atoom reads them again every 30 seconds and after a failed handshake, so a renewal needs no restart. Callers present no certificate. The `--spiffe-*` flags of atoom are refused.
- **A projected ServiceAccount token on every call.** atoom's `satoken` verifies it against the cluster's key set before the message is read: the issuer (`--token-issuer`, an exact string), the audience and the expiry. The key set comes from the issuer's discovery document, or from `--token-jwks-url` with its CA (`--token-jwks-ca`) and, for the API server's own key set, the pod's own token (`--token-jwks-bearer-file`).
- **One audience per project.** `--token-audience` must be `audit-seal.<project>`, such as `audit-seal.example-a`. A token minted for another project's seal host, or for a cloud audience, is refused before the callers are read.
- **The callers are ServiceAccounts**, `--caller sa:<namespace>/<name>=ROLE`. A uid is refused here, as a ServiceAccount is on the socket.
- **Refused at the start:**
  - a role for audit-seal's own ServiceAccount, named by `--self sa:<namespace>/<name>` (required). It holds the cloud role of the keys;
  - a role for a namespace's `default` ServiceAccount;
  - a wildcard, or a name Kubernetes would not take;
  - no writer, or more than one: a seal host on the network serves exactly one project's writer. A Service is reachable from the whole cluster, so another project's writer must not sign this project's checkpoints.
- **How a call is refused.** A token that is missing or does not verify: `unauthenticated`, reason `token`. While audit-seal holds no key set recent enough: `unavailable`, reason `keys`, so the caller retries. A verified ServiceAccount with no role: `permission_denied`, reason `caller`. A call the role may not make: `permission_denied`, reason `rule`. The token is never logged; a refusal logs the ServiceAccount when the token verified.
- **The health port.** `--health-listen ADDR` serves plain HTTP for the kubelet: `GET /livez` answers 200 while the process runs, `GET /readyz` answers 200 once the key set is in and 503 before. It names no caller and no key.
- **The rules and the keys do not change.** `seal.Decide` is the same table. The replicas of a project share its KMS keys and its strict store of wraps; more than one replica needs `key/awskms`.
- **What stands in front.** A NetworkPolicy admits only the allowed callers' pods to the TLS port. It is the first wall; the token is the second. The chart that holds it is planned.

## Tests

`go test ./...` in this directory, or `just go-test` at the root. They never reach AWS or a cluster.

- A table of every role, every call of the block and every purpose, decided by the rules.
- A store that declares lossy durability, or none, refused at the start.
- End to end over real UNIX sockets, with `key/software` and a strict in-memory store served beside it: the writer signs, seals in a tenant's scope and its own, and is refused `Open`; an emitter hashes and is refused the rest; a uid with no role is refused at the socket; and what the writer sealed opens under the same keys and wraps.
- End to end on the network listener, with atoom's `sockettest`: a TEST ONLY CA and a fake issuer of projected tokens. The writer signs and seals over TLS with its token and is refused `Open`; an emitter of another namespace hashes; a ServiceAccount with no role, a `default` one, the seal host's own and another project's writer are refused with the reason `caller`; a token of another project's audience, of a cloud audience, of another issuer, expired, signed by an unknown key, or none, is refused with the reason `token`; a client that expects another server name refuses the certificate. Without a key set, `/readyz` answers 503 and a call `unavailable`.
- The refusals at the start: neither or both of `--socket` and `--listen`, an audience that is not `audit-seal.<project>`, `--self` missing or given a role, a `default` ServiceAccount, a wildcard, no writer or two, a uid on the network and a ServiceAccount on the socket.
