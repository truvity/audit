# 0031. On Kubernetes, `audit-seal` is a pod of its own, and the writer reaches it over TLS with a projected ServiceAccount token

Status: accepted, 2026-11-30 (the maintainer's decisions C1–C5). Partly supersedes [0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md): on Kubernetes, the seal host's place beside the writer in the same pod and its rules by the caller's uid. Partly superseded by [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md): the seal hosts of an environment share one KMS wrapping key; the log key and the store of wraps stay the project's. Partly superseded by [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md): C1 and C3, a list of issuers, and callers named by canonical workload name. Partly superseded by [0047](0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md): the audience of a project (C1), one writer for each seal host (C3), and a seal Deployment for each project (C4 and the chart).

## Context

- **The maintainer's decisions (2026-11-30).**
  - Clusters on EKS use EKS Pod Identity only.
  - Bare-metal Kubernetes clusters use IRSA only.
  - audit's code and charts support both.
  - The writer and `audit-seal` run as **two pods**: two Deployments, two ServiceAccounts, each with its own cloud role. The writer's role has the project's bucket and the lease. The seal's role has the KMS keys and the table of the wraps.
- **Why two pods.**
  - Both mechanisms give a role per ServiceAccount, and a pod has one ServiceAccount.
  - In 0020's pod, the writer's container would therefore receive the KMS and wraps rights too.
  - [0002](0002-pieces-and-holders.md) and [0011](0011-evidence-encryption-and-pseudonyms.md) forbid that: the writer never holds what opens what it wrote.
- **What two pods break.**
  - `audit-seal` serves the seal port on a UNIX socket and decides each call by the caller's uid ([0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-seal-host), [seal/](../../seal/README.md)).
  - The writer dials `--seal-socket`.
  - Across pods there is no shared socket and no peer uid.
- **What atoom gives today (0.12.0).**
  - Its `socket` package serves UNIX sockets only.
  - Its guard reads the peer's uid, gid and pid and runs a host's rule over them ([atoom record 0018](https://github.com/truvity/atoom/blob/master/docs/decisions/0018-a-hosts-rule-on-the-socket-guard.md)).
  - atoom has no TCP or TLS server and no check of a caller's token.
  - Its `token` block verifies only tokens of its own form, whose header holds exactly `alg`, `kid` and `typ`. A Kubernetes ServiceAccount token has no `typ`.
- **sluis plans the same hop** for its Kubernetes runtime ([sluis's call graph](https://github.com/truvity/sluis/blob/main/docs/runtimes/kubernetes.md#the-call-graph), not built). A caller presents a projected ServiceAccount token with one audience per callee, checked against the cluster's published key set. A NetworkPolicy stands in front of each callee.
- **What crosses the hop.** A record's plaintext before it is sealed, and a person's identifier before it becomes a pseudonym. These are the most sensitive bytes audit handles.

## Decision

### The shape

- **On Kubernetes, `audit-seal` is a Deployment of its own for each project.**
  - It has its own ServiceAccount and cloud role, behind a Service.
  - The writer is another Deployment, with its own ServiceAccount and role.
  - Neither pod holds the other's cloud rights.
  - EKS (Pod Identity) and bare-metal clusters (IRSA) use the same shape.
  - The cloud identity serves only each pod's own calls to the cloud. It never authenticates the writer to the seal host.
- **The guarantees do not change.** `seal.Decide` does not change. Only the way a caller's role is found changes.
  - The writer may `Sign` and `PublicKey` under `log`, and `Seal` under `evidence` with `MayCreate`.
  - The writer may never `Open`.
  - An emitter may `Mac` under `pseudonym` with `MayCreate` ([0024](0024-the-seal-host-of-audit-and-who-creates-a-pseudonym-key.md)).
  - Every other caller and every other call is refused.
- **Three walls, as on the socket:**
  1. A NetworkPolicy admits only the pods of the allowed callers. It plays the part of the socket's mode and group.
  2. An authenticator proves the caller's workload identity before the message is read. It refuses any other caller with the reason `caller`, as the uid guard does.
  3. The role mapped from that identity decides the call: the rules.
- **A role comes only from an authenticated identity.** It never comes from an address, a pod label or a header the caller writes.
- **Boards keep the socket.** Every host with a shared filesystem keeps the socket, the peer uids and `--caller UID=ROLE`, as [seal/](../../seal/README.md) describes.

### C1. The caller's identity: a projected ServiceAccount token over TLS

- **The token.** The caller sends a projected ServiceAccount token in every request. Its audience is the seal host's project: `audit-seal.<project>`, such as `audit-seal.example-a`.
- **One audience per project.** A seal host accepts only the audience of its own project, so a token minted for one project's seal host is refused by another's. This lock holds before the identity map is read (C3).
- **Verification.**
  - `audit-seal` verifies the token locally against the cluster's published key set (JWKS).
  - It checks the issuer, its own project's audience and the expiry.
  - The identity is the token's subject, `system:serviceaccount:<namespace>:<name>`.
- **The token's life.**
  - The token lives 10 minutes. The kubelet renews it, and the writer reads it again from its file at each connect.
  - It is mounted only into the container that calls.
- **On both platforms.**
  - The API server signs the token. Its key set is served by the API server and is also published by the cluster's issuer, which IRSA requires on bare metal.
  - The check depends neither on Pod Identity nor on IRSA.
  - Its audience is not a cloud audience (`pods.eks.amazonaws.com`, `sts.amazonaws.com`), so no cloud token is accepted and this token is accepted nowhere else.
- **The transport is TLS (C2).** The token is a bearer secret and never travels in the clear.

### C2. TLS is required

- **The seal host's certificate.**
  - The seal host's network listener serves TLS only.
  - Its server certificate comes from the cluster's certificate issuer (cert-manager), for the Service's name.
  - `audit-seal` reads the certificate again when it is renewed.
- **The writer's side.** The writer trusts the issuer's CA bundle and checks the server's name.
- **Callers present no certificate.** Client certificates can be added later without changing the roles, as sluis plans.

### C3. The roles are flags, keyed by identity

- **The flag.** `--caller sa:<namespace>/<name>=ROLE`, repeatable. The bare `UID=ROLE` keeps its meaning with `--socket`.
- **The refusals at the start:**
  - a role for the seal host's own ServiceAccount, as for its own uid today;
  - a role for a namespace's `default` ServiceAccount;
  - any wildcard.
- **One project per seal host.** A seal host takes **exactly one `writer` identity**, in addition to its own project's audience (C1).
  - A Service can be reached from anywhere in the cluster, which a socket inside a pod could not.
  - This rule stops another project's writer from signing this project's checkpoints.

### C4. Two seal replicas; the writer's behaviour when the seal host is down

- **The seal Deployment.**
  - Two seal replicas per project, behind a ClusterIP Service.
  - A PodDisruptionBudget keeps one available.
  - The replicas are spread over zones.
  - A readiness probe runs on a separate health port.
- **Shared keys.**
  - The replicas share the project's KMS keys and its strict store of wraps (0020).
  - When two hosts make one key at once, the block keeps the one that is created first, and the other host uses it.
  - More than one replica needs `key/awskms`. With `key/software` each replica has its own wrapping key and cannot open the other's wraps, so the chart refuses that pair.
- **The writer's behaviour when the seal host is unreachable stays as built.**
  - At the start, the writer asks for `PublicKey` before it competes for the lease. A failure stops the process, so a replica that cannot reach the seal host never takes the lease.
  - A failed `Seal` in a batch writes and acknowledges nothing. The writer closes the stream and tries again after 1 s, doubling up to 30 s, and keeps its lease. JetStream delivers the messages again.
  - A failed `Sign` of a checkpoint stops the process. The next holder adopts the written bundles and signs the missing checkpoint ([0008](0008-the-log.md#sealing)).
  - Nothing is lost while the stream's retention outlasts the outage (0020).
- **The batch budget.** The network round trips (up to 256 `Seal` calls and one `Sign` per batch, over HTTP/2) count toward the 30 s budget of [0026](0026-the-writers-batch-bound-and-the-ack-wait.md). They are measured on the first deployment.

### C5. atoom builds the network mode (B16); audit waits for it

The TCP listener with TLS, the authenticator hook (projected ServiceAccount tokens verified against the cluster's key set) and the client are built in atoom, as step **B16** of [atoom's plan](https://github.com/truvity/atoom/blob/master/docs/plan.md): "a network listener for the socket: TLS plus a workload-identity authenticator, with the matching client". B16 is planned, and its record is being written.

- **Who builds it.** sluis's maintainers build it there; sluis's Kubernetes runtime needs the same thing.
- **What audit does.** audit uses the step when it is released. audit builds no copy of its own.
- **What waits.** The writer's deployment on Kubernetes waits for that release. Boards do not wait.

### What audit changes when the atoom step is released

- **`seal`.**
  - `Callers` is keyed by an identity: a uid on the socket, or a ServiceAccount on the network.
  - `Callers` enforces C3's refusals and the one writer identity.
  - `Rules()` reads the identity that atoom's socket or network guard put in the context.
- **`audit-seal serve`.**
  - A network listener with its TLS certificate and key, as a switch beside `--socket`: exactly one.
  - The token's audience (`audit-seal.<project>`), issuer and key set.
  - A health port.
  - The identity in its logged facts.
- **`audit-writer serve`.**
  - `--seal-url https://…` as a switch beside `--seal-socket`: exactly one.
  - The CA bundle and the server name.
  - The token file, read at each connect, as `--nats-token-file` is.
- **Tests.**
  - End to end over TLS with a fake key set.
  - The identities: unknown, the wrong audience (another project's included), expired, `default`, and the seal host's own.
  - A writer of another project, refused.
  - Neither or both switches, refused.

### What the installation's chart holds, per project

- **The writer.**
  - A Deployment `audit-writer` of two replicas, with its own ServiceAccount and the role for the bucket and the lease.
  - A projected token volume (audience `audit-seal.<project>`, 600 s), mounted in the writer only.
- **The seal host.**
  - A Deployment `audit-seal` of two replicas, with its own ServiceAccount and the role for KMS and the wraps.
  - A ClusterIP Service.
  - A cert-manager `Certificate` for the Service's name, with the CA bundle mounted in the writer.
  - The PodDisruptionBudget and the zone spread.
- **Both pods.**
  - On EKS, the roles are Pod Identity associations; on bare metal, IRSA annotations.
  - `automountServiceAccountToken: false`.
- **The NetworkPolicy.**
  - Default-deny ingress in the namespace.
  - On the seal pods, ingress on the TLS port from one `from` entry with the writer pods' labels, and one entry per emitter that joins a `namespaceSelector` and a `podSelector`, so that both must match.
  - On the writer pods, egress to the seal pods on that port, DNS, NATS and the cloud endpoints.
  - On the seal pods, egress to DNS, the cloud endpoints and the API server's key set.
  - Labels are not identities; that is why the token check stands behind this wall.
  - The cluster's network plugin must enforce NetworkPolicy, which not every plugin does.
- **Removed:** the two-container pod, the shared socket volume and `--socket-gid`.

### What stays unchanged

- Boards: the socket, the peer uids, `--socket-gid`, and the socket directories of [seal/](../../seal/README.md).
- The rules table (`seal.Decide`), the purposes and `MayCreate` ([0024](0024-the-seal-host-of-audit-and-who-creates-a-pseudonym-key.md)).
- The seal addresses and the envelopes ([0011](0011-evidence-encryption-and-pseudonyms.md), [0025](0025-a-record-with-no-tenant.md)).
- The keys: one log key per project, the KMS keys shared by a project's seal hosts, the strict store of the wraps, and `--installation`.
- The lease, its epoch, the fence, and one log per project ([0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#one-active-replica-by-lease)).

### What this record overtakes in 0020

For Kubernetes only:

| 0020 says | Now reads |
|---|---|
| "by the caller's uid on the socket" | "by the caller's identity, proved by its projected ServiceAccount token over TLS" |
| "It runs beside each writer replica, in the same pod as a separate container with its own uid" | "a Deployment of its own per project, reached through a Service" |
| The first deployment's "each a pod of two containers (`audit-writer`, `audit-seal`), each its own uid, sharing a socket directory" | "two Deployments, the writer's and the seal host's, each with its own ServiceAccount and role" |

The rest of 0020 stands.

## Built and planned

Status note, 2026-12-18: the seal host's one-issuer mode of C1 and C3 is built in `seal` and `audit-seal serve`, on the shared verifier of atoom's socket v0.18.0: REQ-AUDIT-263 to 266 are done and REQ-AUDIT-262 is partial. C1 and C3 are partly superseded by [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md), whose list of issuers is built beside this mode. The text below is as written when the record was accepted.

Nothing of this record is built. The build waits for atoom's B16 (C5), which is planned. After that step, in order:

1. `seal` and `audit-seal`.
2. `audit-writer`.
3. The chart.
4. The first deployment on Kubernetes.

The rows are REQ-AUDIT-262 to 266, all planned.

## Consequences

- The writer's pod holds no right to KMS or the wraps on any platform. That is stronger than 0020's same-pod form.
- Each project runs two Deployments, a Service, a certificate and a NetworkPolicy.
- The seal port is on the pod network:
  - its first wall is a NetworkPolicy instead of a file mode;
  - its second is atoom's token check instead of the uid guard.
- Calls from the writer to the seal host gain a network round trip, within 0026's budget.
- An outage of the seal host stops the project's sealing but loses nothing.
- The writer's first deployment on Kubernetes waits for atoom's B16.
- Boards and Kubernetes share one rules table and one test of it.

## Roads not taken

- **Mutual TLS with workload certificates from the cluster's certificate issuer, the role taken from the certificate's URI SAN.**
  - The identity would be whoever can get that certificate. With a plain `Certificate`, that is whoever can read its Secret.
  - Binding a certificate to a pod's ServiceAccount needs cert-manager's SPIFFE CSI driver and an approver policy for each URI.
  - It can be added later as a further check on the transport.
- **Token review (`TokenReview`) in place of the key set.**
  - It refuses a deleted pod's token before the token expires.
  - But it needs an API call for each new token, and the right to create token reviews.
  - sluis does not use it either.
- **No TLS, relying on the network plugin's encryption.**
  - That depends on a cluster setting audit cannot check.
  - The token and the plaintext evidence would travel in the clear on any hop that is not encrypted.
- **One audience, `audit-seal`, for every project.** A token minted for one project's seal host would verify at another's, and only the identity map would refuse it.
- **A self-signed certificate made by `audit-seal` and pinned by the writer.** The pin would need a second channel at every start and every rotation.
- **The callers in a mounted file, or in a signed `AuditLog` field.**
  - The file is an unsigned path that decides who may seal.
  - The `AuditLog` field changes a kind's schema ([0023](0023-the-fields-of-the-configuration-kinds.md)) for a deployment detail.
- **One seal replica.** Every restart of the seal host would pause the project's sealing.
- **One seal pod per writer replica, paired by affinity.** Two Services per project, and no gain over two replicas behind one Service.
- **audit building the network mode itself, now or until atoom has it.** It would mean a second transport outside atoom, which atoom record 0018 set out to end, and sluis would build its own again.
- **One pod, with the cloud credentials limited to the seal host's container.** Pod Identity hands its credentials to every container of the pod.
- **The writer authenticated by its cloud role, for example a signed `GetCallerIdentity`.** It ties the hop to AWS and to an identity mechanism that differs between the platforms.
- **A service mesh.** No mesh runs in these clusters, and its identity would sit outside audit's tests.
- **A proxy in the seal pod that authenticates and forwards to the unchanged socket.** The proxy would become the one caller of every role.
- **A role taken from a pod label or a source address.** Anyone who can create a pod in the namespace can set either.
- **The NetworkPolicy alone.** It is the socket's mode without the uid guard.
