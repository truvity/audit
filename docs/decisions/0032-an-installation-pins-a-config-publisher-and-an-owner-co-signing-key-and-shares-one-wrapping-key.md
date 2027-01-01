# 0032. An installation pins a config publisher and an owner co-signing key, and the seal hosts of an environment share one wrapping key

Status: accepted, 2026-11-30 (the maintainer's decisions, 2026-11-30). Partly supersedes [0027](0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md): the co-signer's kinds in the writer's pins file. Partly supersedes [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md): the wrapping key is the environment's, not the project's. Partly superseded by [0041](0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md): the config publisher, the owner co-signing key and `audit-config sign` and `verify`, because no configuration document is signed; the one wrapping key for each environment and the seal hosts' rules stand. Partly superseded by [0045](0045-every-data-key-has-a-recovery-key.md): a recovery key is a second recipient of every data key; the one wrapping key for each environment stands. Partly superseded by [0047](0047-the-products-of-one-scope-share-a-seal-host-and-a-reader.md): the log key and the store of wraps of each project, and the installation's name.

## Context

- **No record says which keys sign audit's documents.** [0015](0015-configuration-kinds.md) says the documents are signed before use. [0027](0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md) fixes the shape of the writer's pins file, not which keys an installation pins. The writer does not start without a signed `AuditLog` and `AuditCatalogue` ([0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7)), and nothing signs them yet.
- **The signed config format has two roles** ([sluis's signed config](https://github.com/truvity/sluis/blob/main/docs/reference/signed-config.md#verifying-a-document)). A document needs a valid signature of one publisher key that has no `co_signs`, and of every pinned key whose `co_signs` names the document's kind. atoom's `policy.VerifyDocument` checks both, and the writer calls it.
- **sluis names its kinds as its registry does:** `KeyPlan`, `Boundary`, `AuditLog`. A `co_signs` list in sluis's bootstrap file holds those names. [0027](0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md) says a lower-case name has "the shape of sluis's kinds". It has not. The writer refuses `KeyPlan` in a `co_signs` list.
- **`audit-seal` holds two keys in its key driver:** `wrapping` (ECDH P-384, key agreement) and `log` (ES256, sign) ([seal/](../../seal/README.md#run-it)). With `key/awskms` both are KMS keys. [0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) says the replicas share "the project's KMS keys", so each project would have its own wrapping key.
- **How a wrap is bound.** atoom's `seal` block wraps each data key for a recipient's P-384 key by ECDH-ES. The key derivation of a wrap binds the wrap domain, the installation (`--installation`), the scope (the tenant), the purpose, the generation and the recipient. It does not bind anything else.

## Decision

### The config publisher and the owner co-signing key

- **Each cloud installation pins a config publisher for each environment.** It is a KMS key of the spec `ECC_NIST_P384` and the usage `SIGN_VERIFY`. It signs every config kind of the installation, audit's and those of other products. In the pins it has no `co_signs`.
- **Each cloud installation also pins an owner co-signing key.** It is a KMS key of the same spec and usage. Its key policy lets only the owner's principal call `Sign`. In the installation's publisher list its `co_signs` is `[KeyPlan, Boundary, AuditLog]`.
- **The writer's pins file holds both keys.** The co-signer's `co_signs` there names only the kinds that audit reads: `[AuditLog]`.
  - An `AuditLog` needs the config publisher's signature and the owner's.
  - An `AuditCatalogue` and a `Meter` document need the config publisher's alone.
- **A board pins an owner publisher card instead,** a P-384 key on a hardware card, as its config publisher. Its pins file has the same shape.
- **What this record overtakes in 0027:** "One publisher list, rendered once, pins the keys of sluis's documents and audit's" now reads "The writer's pins file is rendered from the installation's publisher list. Each co-signer's `co_signs` is cut to the kinds audit reads. A co-signer that co-signs none of them is left out." The shape of the file, its checks and the rest of 0027 stand.

### Who signs, now and later

- **The owner signs now.** `audit-config sign` (below) signs a payload with the config publisher and, for an `AuditLog`, with the owner co-signing key. The owner runs it with the owner's own cloud credentials.
- **Later, signing is automated.** A promotion step of the installation's delivery pipeline (`config-publish`) signs with the config publisher through a signer in the cluster, or through sluis's signing API. Neither is built.
- **The owner co-signing key is never automated.** No pipeline and no signer in a cluster may use it. So an `AuditLog` still needs the owner after signing moves.
- **When signing moves, nothing else changes:** the documents, the pins file and the writer.

### `audit-config`

A program of audit that signs and checks the documents. It is planned, and comes in its own pull request.

| Command | What it does |
|---|---|
| `audit-config render --kind KIND --in FILE --seq N` | Checks a payload by the loader's rules for its kind, and prints the kind, the `seq` and the SHA-384 of the bytes that `sign` would sign |
| `audit-config sign --kind KIND --in FILE --seq N --publisher-kms KEY --publisher-kid KID [--cosign-kms KEY --cosign-kid KID] --out FILE` | The same check. Then the ES384 JWS in the general JSON serialisation, one signature per key, each by KMS `Sign` (`ECDSA_SHA_384`) over the SHA-384 digest of its signing input. It refuses to write a document that does not verify under the keys' own public keys |
| `audit-config verify --pins FILE --in FILE` | The writer's checks of one document: the pins file's rules, the signatures with the co-signers, the `seq`, and the payload's rules |

The AWS region and credentials come from the AWS SDK's own chain. No environment variable of audit's carries a setting.

### One wrapping key for each environment

- **Every project's seal hosts in a cloud environment use one KMS wrapping key,** of the spec `ECC_NIST_P384` and the usage `KEY_AGREEMENT`. `audit-seal` takes it as `--kms-key wrapping=<key>`. The `log` key stays the project's.
- **Each project keeps its own strict store of wraps,** a table that only that project's seal role may read and write.
- **The wrap's bound data names the project.** Every seal host of a project names an `--installation` that is unique to the project in its environment, such as `<environment>/<project>`. The derivation binds it with the scope, so a wrap copied into another project's store does not open there.
- **The key policy of the wrapping key** gives `DeriveSharedSecret` and `GetPublicKey` to the seal role of each project of the environment, and nothing else.
- **`audit-seal` takes this as built.** No code changes. The purpose of the KMS key is `wrapping`: `--kms-key evidence=<key>` is refused, because an `evidence` key is a data key in the store of wraps and not a KMS key.
- **What this record overtakes in 0031:** "The replicas share the project's KMS keys and its strict store of wraps" now reads "The replicas share the project's log key, the environment's wrapping key and the project's strict store of wraps". "The KMS keys shared by a project's seal hosts" now reads "the project's log key and the environment's wrapping key". The rest of 0031 stands.

## Consequences

- **An `AuditLog` changes only with the owner's signature.** A config publisher or a pipeline alone can change a catalogue or a meter, but not a project's bucket, logs, lock or retention.
- **The writer needs no change.** It verifies a co-signer's signature already, through atoom's `policy.VerifyDocument`.
- **One wrapping key for each environment, not one for each project.** A new project adds a table, a role and a grant on the key, and no key.
- **The wall between projects is the grant on the store of wraps.** A seal role that may use the shared wrapping key, and that is given read on another project's table, can open that project's data keys. That role must never be given another project's table.
- **A compromise of the wrapping key reaches every project of the environment,** and its rotation rewraps every project's data keys. With a key per project, both stayed in one project.
- **`--installation` is part of every wrap.** A seal host that names another value cannot open the wraps it made before. The value is fixed before the first wrap of a project. Nothing is deployed yet, so no wrap is made again.

Open: should the writer accept sluis's registry names (`KeyPlan`, `Boundary`) in `co_signs`, so that the installation's publisher list is used unchanged?

A holds until this is decided.

| Option | Pros | Cons |
|---|---|---|
| A. No. The renderer cuts each co-signer's kinds to audit's, as above | No change to the writer; the file names nothing the writer does not read | Two renders of one list to keep in step |
| B. Yes. The writer also takes a name of the shape `[A-Z][A-Za-z0-9]*` | One file for sluis and audit, as 0027 meant | A change of the writer and of its rows; the writer still cannot tell a real sluis kind from a typo |

## Roads not taken

- **A wrapping key for each project,** as 0031 had it. One more KMS key for each project, for an isolation that the store of wraps and the bound data already give.
- **Wraps for several recipients** (atoom's `Recipients`): a project's key and an environment's key for each data key. Two wraps for each key, and a second key that opens every project anyway.
- **The co-signer on every kind of audit.** The catalogue and the meters change with a product's release, so the owner would sign every release.
- **A software key in a file for the config publisher.** The key could be copied. A KMS key never leaves the key service, and its use is logged by the cloud.
