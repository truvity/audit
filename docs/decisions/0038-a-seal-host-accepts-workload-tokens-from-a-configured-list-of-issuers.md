# 0038. A seal host accepts workload tokens from a configured list of issuers

Status: accepted, 2026-12-15 (the owner's decisions on the pull request). Built in the seal host on 2026-12-18, with the differences and the added rules under [Built and planned](#built-and-planned); the rows are REQ-AUDIT-279 to 285. The owner answered its four questions on the pull request on 2026-12-15, each as recommended, in [The owner's choices](#the-owners-choices). It partly supersedes [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) (C1 and C3: a list of issuers, and callers named by canonical workload name), [0002](0002-pieces-and-holders.md) (the transport's identity line also takes a verified workload token) and [0013](0013-access.md) (the token-source declaration takes a list of issuers), and their Status lines say `Partly superseded by 0038: ...`. Partly superseded by [0047](0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md): the audience of a project, and exactly one writer.

## Context

- **What 0031 decides today.** A seal host verifies one projected ServiceAccount token, from one issuer, with one audience: `audit-seal.<project>` (C1). It says that no cloud token is accepted (C1, "On both platforms"). `audit-seal serve --listen` is built that way, with one `--token-issuer` and one `--token-audience` ([seal/](../../seal/README.md#on-the-network)).
- **The platform has chosen its workload identity.**
  - A call between services carries a `Workload-Token` header. A gate beside the receiving service verifies it.
  - The token is issued by the cloud that runs the caller: a Kubernetes projected ServiceAccount token (EKS), an Entra managed-identity token (Container Apps included), or an AWS STS web-identity token (`sts:GetWebIdentityToken`) for a Lambda function.
  - No token service of ours runs. A token carries one audience, the receiver's own, and is short-lived: 300 s by default (see C1).
  - A workload has one **canonical name**: `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>`. It is a name only. No certificate comes with it.
  - A receiver allows its callers by lists generated from the platform's catalogue of service calls.
- **What does not fit.**
  - A seal host has one issuer, so a caller outside the seal host's own cluster cannot be admitted.
  - [0004](0004-the-record-format.md) names the actor as the emitting component, and has no rule for a record whose actor is a caller that a gate verified.
  - The verifier atoom ships (`socket/satoken`) checks one issuer, one audience and one key set. It cannot hold a list ([atom record 0027](https://github.com/truvity/atoom/blob/master/docs/decisions/0027-a-network-listener-with-tls-and-workload-identity.md)).
- **Later.** A further issuer can be added beside the cloud issuers (dual trust), and the cloud issuers can then be retired. This record makes room for that by making the issuers a list. It does not add one.

## Decision

### C1 amended: a list of issuers, one audience

- **A seal host takes a configured list of issuers.** An entry names:
  - the issuer, as an exact string, and where its key set is read;
  - the algorithms it may sign with, a closed list ([question 1](#1-the-algorithms-accepted-for-each-issuer));
  - the longest lifetime it accepts, its cap;
  - the callers it allows, as a list of subjects, each with the canonical name it maps to.
- **The lifetime cap is per issuer.** The default is 300 s. The cluster's own issuer is set to 600 s, because Kubernetes issues a projected token for no less than 10 minutes as read (not tested here). Each other issuer (Entra, AWS) gets its own value once it is measured, and keeps the default until then. The check is on `exp - iat`. The cloud's own lifetime is accepted up to the configured cap and no longer: a token that lives longer is refused.
- **The audience is still the seal host's own, and only that.** Every issuer's token must carry exactly one audience, `audit-seal.<project>`. The lock of C1 holds before the callers are read, and for every issuer alike. A token minted for another project's seal host is refused, as today.
- **Identity is the issuer plus the subject**, mapped to the canonical name by the entry's list. The same subject string from two issuers is two identities, and a subject the entry does not list is refused with the reason `caller`.
- **The lists are generated from the catalogue of service calls,** by the platform, and handed to the seal host as flags, as [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) holds the callers today. The seal host reads no catalogue. The flag form is left to the code that builds it.
- **A cloud-issued token is accepted only when its audience is the seal host's own.** A token with a cloud's default audience, such as `sts.amazonaws.com` or `pods.eks.amazonaws.com`, is refused at the audience check, as today.

What this does to the words of 0031:

| 0031 says | Now reads |
|---|---|
| C1, "Its audience is not a cloud audience (`pods.eks.amazonaws.com`, `sts.amazonaws.com`), so no cloud token is accepted and this token is accepted nowhere else." | "Its audience is the seal host's own, `audit-seal.<project>`, and never a cloud audience (`pods.eks.amazonaws.com`, `sts.amazonaws.com`). A token minted for a cloud's own purposes is refused. A token that a cloud issued for `audit-seal.<project>` is accepted when its issuer is on the list, and it is accepted nowhere else." |
| C1, "It checks the issuer, its own project's audience and the expiry." | "It checks that the issuer is on its list, its own project's audience and the expiry, and that the lifetime is within the entry's cap." |
| C1, "The identity is the token's subject, `system:serviceaccount:<namespace>:<name>`." | "The identity is the issuer and the subject, mapped to the canonical name." |
| C1, "The token lives 10 minutes." | "The token lives as long as its entry's cap allows: 300 s by default, 600 s for the cluster's own issuer." |

The rest of C1 stands: one audience per project, local verification against a published key set, TLS (C2) and no token in the clear.

### C3 amended: the callers are canonical names

- **`Callers` is keyed by the canonical name.** The short form `sa:<namespace>/<name>` of 0031 names the same workload in the seal host's own cluster and keeps its meaning there. A uid still goes only with `--socket`.
- **C3's refusals apply to canonical names:** a role for the seal host's own ServiceAccount, a role for a namespace's `default` ServiceAccount, and any wildcard. A canonical name that has a wildcard anywhere, or whose last part is `default`, is refused at the start.
- **Exactly one writer identity stays.** A seal host takes exactly one `writer` canonical name, whichever issuer vouches for it.

### The other records

- **[0002](0002-pieces-and-holders.md), the transport's identity line.** "The transport authenticates every emitter by its platform identity: the peer uid of a Unix socket, an IAM role, NATS credentials, or a service-account token" gains: "or a workload token that a gate verified. Its verified name is recorded." What the gate records is for record 0039, a separate proposal.
- **[0013](0013-access.md), "Who the caller is".** The token-source declaration takes a list of issuers, as the seal host does, so one declaration form serves both. The reader's audience rule (the front's registered client) is not changed here. The token-source declaration stays **planned**, as 0013's "Built and planned" has it.

### How a record names a verified caller

This is decided. Record 0039, a separate proposal, says who writes the record and when.

- **The actor.** `actor.user.uid` is the verified canonical name, in clear, with `actor.user.type_id` 4 (workload or client, [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event)).
  - **Type 4 is an extension beyond OCSF 1.9.0's user-type list** (0, 1, 2, 3 and 99). It is defined by 0004, not by OCSF. The generated schema must allow it, and a tool that checks the type strictly against OCSF 1.9.0 will not know it.
  - A workload name names a ServiceAccount of the platform's catalogue. It is not personal data, so it needs no pseudonym and no key.
  - **Is type 4 pseudonymised today? No code writes it.** The emitter writes the actor as `<component>@<scope>`, in clear, with type 3. A workload or a client that is the subject of a record is a keyed pseudonym, in the `user` object of an Authentication record or in `resources[].uid` of an API Activity record, also with type 3 ([0011](0011-evidence-encryption-and-pseudonyms.md#pseudonyms), `emitter/emitter.go`). The words "a person or an external actor is a keyed pseudonym" ([0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event), 0011) can be read to cover a workload.
  - **The change, stated plainly:** a canonical workload name that a gate verified is not pseudonymised. The pseudonym rule of 0004 and 0011 stays for a person and for any workload or client that is the subject of a record. It does not apply to the verified actor of type 4.
  - **Question 4** asked whether to keep 4. The owner kept it ([question 4](#4-the-user-type-of-a-verified-workload)).
- **The issuer.** The issuer goes in a new **optional**, closed member of the product object, `unmapped.<product>`. It is a minor release of the product's catalogue, as [0004](0004-the-record-format.md#one-product-object) allows: a field is only added, and a new field is optional. The member's name is the product's to choose; the shape is `ident`.
- **The transport's name stays where it is.** `src_endpoint.name` is the name the transport gave, a node name or a constant. Its type, `source`, refuses `:`, `/` and `@` ([action table and catalogue](../reference/action-table-and-catalogue.md)), so a canonical name cannot go there.
- **The shape fits.** A canonical name is within `ident`'s 256 characters and its alphabet.

### The verifier

- **One shared verifier, with several issuers and an audience the caller chooses.** It comes from atoom, as atoom's shared token verifier. It is planned there, and audit builds no copy ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md#c5-atoom-builds-the-network-mode-b16-audit-waits-for-it), C5).
- **What it must do for audit:** read each issuer's key set remotely, keep each in its own cache, take the audience as an argument per call, and report a refusal as one fixed word that never carries the token.
- **Until it is released,** the seal host keeps today's single issuer. Nothing here is built.

## Built and planned

Built: the list of issuers and the canonical-name callers in `seal` and `audit-seal serve` ([seal/](../../seal/README.md#a-list-of-issuers)), on atoom's shared verifier (`socket/jwks`, socket v0.18.0): `--issuer`, `--issuer-subject`, canonical `--caller` and `--self`, one key set for each issuer, one audience, and the refusal of a verified subject that its issuer does not list with the reason `caller`. The one-issuer mode of 0031 is kept beside it. Planned: the optional member in the catalogue and the emitter's actor of type 4; the gate's record (record 0039).

How the build differs from the record, and what it adds:

- **`typ` is not required in an entry.** An entry's `typ` defaults to none and `JWT`, and may list `at+jwt`. The algorithm list bounds what a forged token can use, and the exact audience with the refusal of an ID token covers the confusion of one kind of token for another, so a required `typ` would add a value to write and no check. An issuer that follows RFC 9068 sets `typ=at+jwt` in its entry.
- **The key-set bounds are atoom's defaults, not the numbers proposed in choice 2.** The last good set is kept for 24 h, a key-set response is read to at most 256 KiB, and a set holds at most 64 keys; the refresh and the retry timing are atoom's. A set older than the keep-last-good time still makes the host answer `keys`.
- **The `sa:<namespace>/<name>` short form belongs to the one-issuer mode only** (C3). With a list of issuers a caller is a canonical name, and `sa:` and uid callers beside it are refused.
- **Rules the build adds to C3.**
  - A subject of the Kubernetes form `system:serviceaccount:<namespace>:<name>` is checked against the canonical name it maps to: it must be well formed, not the `default` ServiceAccount, and map to its own namespace and ServiceAccount, so that the refusals of the `default` account and of the seal host's own account bind to the token's identity and not to a label.
  - The Kubernetes subjects of one issuer must map to one trust domain and one cluster, the first given saying which; two issuers may map to two clusters.
  - A Kubernetes subject that maps to the namespace and ServiceAccount of `--self` is refused in any cluster, since no seal host calls another. A subject of another form, such as a cloud's opaque one, is taken as it is.
  - An entry's lifetime cap is at most 1 h; two entries may not name one `jwks-url`.
  - `/readyz` follows the issuers that vouch for the writer: ready while any one of them has a key set, not ready while none has, whatever the state of an issuer of emitters alone.

The rows are REQ-AUDIT-279 (the closed algorithm list), 280 (the lifetime cap and the skew), 281 (the one audience), 282 (the issuer and the exact subject, and the reason `caller`), 283 (fail closed for each issuer), 284 (the canonical refusals and the subject binding) and 285 (readiness by the writer's issuers), all done. REQ-AUDIT-263 stays the row of the one issuer.

## The owner's choices

Each has options, their pros and cons, and the recommendation that was made. The owner decided all four on the pull request on 2026-12-15, each as recommended.

### 1. The algorithms accepted for each issuer

| Option | Pros | Cons |
|---|---|---|
| A. One list for every issuer (RS256, ES256, ES384) | One rule to test | An issuer that signs with one algorithm still accepts the others, which widens what a leaked key could forge |
| **B. A closed list in each entry, from RS256, ES256 and ES384 only, with no default** | Each issuer accepts what it signs with. A missing list is a refusal at the start | The operator writes one more value |
| C. Whatever the key set's keys declare | Nothing to configure | The issuer's own document widens the host's trust |

Decided: **B** (the owner's choice, 2026-12-15), as recommended. The token's algorithm must be on the entry's list and must match the key's type. `none` and every symmetric algorithm are refused whatever the entry says. Which algorithm each cloud signs with is to be confirmed from its published key set before the entries are written (read, not tested).

### 2. The key set's cache and refresh bounds

| Option | Pros | Cons |
|---|---|---|
| A. Read at start and again on an unknown `kid` | Simple, and a rotation is seen at once | Any caller can force a read of the issuer's endpoint by sending an unknown `kid` |
| **B. Refresh on a period, and on an unknown `kid` at most once in a window** | A rotation is seen, and a flood of unknown `kid`s costs one read | Two numbers to choose |
| C. Read at start only | No traffic to the issuer | A rotation needs a restart |

Decided: **B** (the owner's choice, 2026-12-15), as recommended. It is how 0031 and the seal README already behave for the one issuer: while no key set is recent enough the host answers `unavailable` with the reason `keys`. Proposed bounds, to be measured: a refresh each hour, an unknown `kid` read at most once a minute, a key set older than 24 h makes the host answer `keys`, a response size cap and a timeout of 5 s for each read. Each issuer has its own cache, so one issuer's outage does not stop another's.

### 3. The clock skew

The lifetime cap is decided (C1): per issuer, 300 s by default, 600 s for the cluster's own issuer. The question was the skew allowed on `exp` and `iat`, and the value for each cloud issuer once measured.

| Option | Pros | Cons |
|---|---|---|
| **A. A default of 60 s that an entry may lower and never raise above 5 minutes** | Follows atoom's verifier (read in atom record 0027). Tight, and an issuer with a good clock can go lower | A cloud issuer with a drifting clock needs a measured exception |
| B. A fixed 60 s for every issuer | One rule | No room for an issuer that needs less |
| C. 5 minutes for every issuer | Never refuses on skew | As long as the cap itself, so it doubles the replay window of a 300 s token |

Decided: **A** (the owner's choice, 2026-12-15), as recommended. The cap of each cloud issuer is measured on a real token before its entry is written (read, not tested).

### 4. The user type of a verified workload

Type 4 is an extension beyond OCSF 1.9.0's user-type list (0, 1, 2, 3 and 99, as the emitter's comment gives it). [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event) defines it as "workload or client".

| Option | Pros | Cons |
|---|---|---|
| **A. Keep 4 as 0004 names it, and let the generated schema allow it** | As decided. A workload actor is told apart from a component (3) | An extension: a tool that checks the type strictly against OCSF 1.9.0 will not know 4 |
| B. Use 3 (System), as the emitter does for a workload subject, and tell the two apart by the issuer member | Inside OCSF 1.9.0 | A verified caller and the emitting component look alike without the member. Contradicts the decision |
| C. Use 99 (Other) | Inside OCSF 1.9.0 | Says nothing about the kind |

Decided: **A** (the owner's choice, 2026-12-15), as recommended, with the schema generator and the emitter's table of types changed in the same release, and the OCSF toolkit's check in CI set to accept it. If the toolkit refuses 4, bring the question back.

## Consequences

- A caller outside the seal host's cluster can be admitted, on the strength of its cloud's own token and a catalogue-generated list. No token service of ours has to run, and none can be down.
- The audience lock of C1 is unchanged: a cloud token is useful at the seal host only if it was minted for it.
- Each issuer adds a key set to fetch and a cache to keep. A cloud's outage affects only that issuer's callers.
- A record that names a verified caller carries the canonical name in clear. A reader of the log sees which workload acted. It cannot be erased by the crypto-shredding of [0011](0011-evidence-encryption-and-pseudonyms.md), and it holds no personal data.
- The product's catalogue gains one optional member in a minor release. A writer that reads the older catalogue refuses a record that carries it until the catalogue is published ([0004](0004-the-record-format.md#the-action-table-the-catalogue-and-validation)).
- The code waits for atoom's shared verifier.

## Roads not taken

- **A token service of our own** (a token exchange that turns a cloud's token into one of ours).
  - It is one more service on every call path, with its own keys, its own outage and its own audit.
  - The clouds already issue short tokens with the audience the receiver asks for.
- **Accepting a cloud's own audience** (`sts.amazonaws.com`, `pods.eks.amazonaws.com`) at the seal host.
  - A token minted for the cloud's own purposes would be accepted here, and any service that sees one could replay it.
  - The audience lock is what makes a token useless anywhere but at its receiver.
- **Widening `src_endpoint.name` to hold the canonical name.** It would change the shape of the class, which is a new major version of the product ([0004](0004-the-record-format.md#the-attributes-a-class-requires)), and the name would then be mixed with the transport's names.
- **Identity from the subject alone.** Two issuers can use the same subject string for two workloads. The issuer is part of the identity.
- **One audience for all issuers and projects.** 0031 refused it for projects, for the same reason.
- **Certificates from the cluster's certificate issuer or a SPIFFE workload API for these calls.** 0031 recorded why callers present none. The canonical name is used as a name only.
