# 0027. The writer's publisher pins file reuses sluis's `publishers` block

Status: accepted, 2026-11-30 (the maintainer's decision on the writer's binary, 2026-11-30). Partly superseded by [0032](0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md): the writer's pins file is rendered from the installation's publisher list, with each co-signer's `co_signs` cut to the kinds audit reads. Partly superseded by [0041](0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md): the whole of its decision, because no configuration document is signed and there are no publisher pins; the record moves to `archive/` when `--publisher-pins` is removed.

## Context

- **The writer verifies its documents under publisher pins** that its host gives it, never a document ([0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#the-configuration-before-b7), [0023](0023-the-fields-of-the-configuration-kinds.md)). `audit-writer` takes them from the file of `--publisher-pins`. No record fixed the shape of that file.
- **sluis already has one.** Its bootstrap file holds a `publishers` block: the trust anchor of sluis's own signed config ([sluis's bootstrap file](https://github.com/truvity/sluis/blob/main/docs/reference/bootstrap-file.md#publishers)).
- **"Two kinds, one source."** A sluis that switches writers publishes audit's documents from the same source as its own ([0025](0025-a-record-with-no-tenant.md)). Their signatures are checked under the same publishers, so one publisher list should serve both.

## Decision

- **The pins file holds sluis's `publishers` block, exactly.** It has a top-level `publishers` list and nothing else. Each entry has:
  - `kid`: lower-case kebab-case, 1 to 32 characters, starting with a letter, and unique in the list;
  - `public_key`: one PEM `PUBLIC KEY` block of an EC P-384 key, and nothing around it;
  - `spki_sha384`: the SHA-384 of the key's DER SubjectPublicKeyInfo in lower-case hex, refused when it does not match the key;
  - `co_signs` (optional): a list of at least one kind name whose documents need this key's signature as well. Each is one of audit's four kinds (`AuditLog`, `AuditCatalogue`, `AuditWitnesses`, `Meter`) or a lower-case kind name of the shape `[a-z][a-z0-9-]*`, the shape of sluis's kinds in a shared list. An absent `co_signs` is a publisher, and an empty one is refused.

  The list holds at least one entry. Each entry becomes atoom's `policy.PublisherFromSPKI(kid, der, co_signs...)`.
- **The file is plain JSON,** the data of sluis's strict YAML profile: one value, no duplicate key, no trailing data. YAML is not read, so there is nothing to refuse of anchors, aliases or tags.
- **The file is checked as it is opened.** A file that group or others can write, one that is not a regular file, and one whose owner is neither root nor the writer's own uid are refused, as sluis refuses such a bootstrap file. The mode and the owner are read from the file that is read, not from its path before.
- **An error names a path and a rule, never a value.**

## Consequences

- One publisher list, rendered once from the source that renders sluis's bootstrap file, pins the keys of sluis's documents and of audit's. A key rotates in one place.
- A pins file is not a sluis bootstrap file. It holds the block alone, so a renderer writes the block into a file of its own, as JSON.
- A co-signer's kinds are not checked against sluis's registry: the writer takes audit's four kinds and any name of the shape of sluis's. A kind that no document of the writer carries asks for nothing.

## Roads not taken

- **A JSON shape of audit's own** (a kid and the base64 of the key). It would be a second list to render and keep in step with sluis's.
- **The whole sluis bootstrap file, in YAML.** The writer would read a file of another product's settings and carry the strict YAML profile for one block.
