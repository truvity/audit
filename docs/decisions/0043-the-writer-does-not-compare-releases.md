# 0043. The writer does not compare a record's release with the catalogue's

Status: accepted, 2026-12-31 (the owner's decision, 2026-12-31). Partly supersedes [0004](0004-the-record-format.md): the writer's refusal of a record whose release is newer than the catalogue's. Not built yet.

## Context

- **What the writer does today.** It validates each record against the schema of its action in the project's catalogue. Before that it compares two release numbers: it refuses a record whose `metadata.product.version` is newer than the catalogue's `release`, with the reason `release` (REQ-AUDIT-146).
- **The comparison catches little.** An action that the catalogue does not hold is refused with the reason `action`. A product object is closed, so a field that the catalogue does not know is refused by the schema. Both checks look at the record itself. The comparison looks at a number beside it.
- **The comparison refuses good records.** A catalogue rendered with a placeholder release, such as `0.0.0`, refuses every record of the product, although each one fits its schema. A product that releases often must publish a catalogue for each release, also when its action table did not change.

## Decision

- **The writer no longer compares the two releases.** A record is judged by its action and its schema.
- **`metadata.product.version` stays required, and stays a semantic version.** A record without one is refused as today, and one that is not a semantic version keeps the reason `release`.
- **The catalogue keeps its `release`.** It says which release the table came from. It decides nothing.
- **The order of publishing stays.** A catalogue with a new action or a new field is published before its emitters run (REQ-AUDIT-147). A product that emits first has its records quarantined, whole, with the reason `action` or `schema`.

What this does to the words of 0004: "refuses a record whose `metadata.product.version` is newer than the item's release, or is not a version" now reads "refuses a record whose `metadata.product.version` is not a version". The words after it, that a writer with the older catalogue refuses the records of a new major version, hold only for a record that does not fit the older schemas.

### Built and planned

Planned: the change in the writer, its tests, and the pages that name the comparison. In the same change REQ-AUDIT-146 is withdrawn and a new row takes its place. Until then the writer compares.

## Consequences

- A catalogue is published when the action table changes, and not for each release.
- A catalogue with a placeholder release refuses nothing any more.
- **What is lost:** a record of a newer release that uses only known actions and fields, but gives one of them a new meaning, is stored and not refused. Within a major version the rules of the action table forbid such a change, and the build checks what it can see of it. Across a major version the product must rename the action or the field.
- The quarantine sees fewer records with the reason `release`: only those whose version is malformed.

## Roads not taken

- **Keep the comparison and refuse a placeholder at the start.** It removes one trap and keeps the duty to publish a catalogue for each release.
- **Compare the major version only.** It refuses a new major version whose records still fit, and a schema says that better than a number.
- **Warn and store.** A warning on each record of a normal rollout is noise that nobody reads.
