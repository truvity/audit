# 0028. The catalogue names the meters of each action

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30). Partly supersedes [0023](0023-the-fields-of-the-configuration-kinds.md).

## Context

[0006](0006-the-usage-class.md) and [0007](0007-meters.md) say that the action table names the meters an action may carry, and that the writer refuses a meter that the action's entry does not declare (REQ-AUDIT-109). The emitters take the meters of each action in their rows (`Row.Meters` in Go, `Row::meters` in Rust), so an emitter checks them.

The writer reads only signed documents. [0023](0023-the-fields-of-the-configuration-kinds.md) gave `AuditCatalogue` the action names, `actions`, and left the action table, `table`, for later: "The table is added as `table` when its generator moves here." A `Meter` document declares each meter's unit, kind and whether it is retired, but no document says which action may carry which meter. So the writer of the usage step has no signed source for the meters of an action, and it cannot keep REQ-AUDIT-109.

The full table's format is fixed only when its generator moves ([action table](../reference/action-table-and-catalogue.md)). The writer needs one fact of it now: for each action, the names of its meters.

## Decision

- **`AuditCatalogue` gains `action_meters`:** a list of `{action, meters}`, one entry for each metered action. `action` is one of the catalogue's `actions`, listed once. `meters` are the names of its meters, at least one, each once, each the id of a `Meter` item.
- **An action with no entry carries no usage.** A catalogue without `action_meters` is valid, and the writer then refuses every usage event.
- **The unit, the kind and whether a meter is retired are the `Meter` document's,** not the catalogue's. A meter is declared once.
- **The loader checks the form only:** the action is one of `actions` and listed once, and each meter is a meter name listed once. Whether a `Meter` document declares each named meter is the writer's check of a message, so the catalogue and the `Meter` documents may be published in either order. A message whose meter no `Meter` document declares is refused.
- **The full table fills it later.** When the generator moves here and `table` is added, the generator writes `action_meters` from the table's `meters`, and the field keeps its meaning.

The field is in [config kinds](../reference/config-kinds.md#auditcatalogue) and in `config/proto/audit/config/v1alpha1/config.proto`.

**What this record overtakes in 0023.** The sentence "`AuditCatalogue` carries the action names, `actions`, now, with `release`, `policy` and `schemas`" now reads: it carries `actions`, `release`, `policy`, `schemas` and `action_meters`. Everything else in 0023 stands, including `table` for later.

### Built and planned

Built: the field and the loader's check of its form ([config/](../../config/README.md)). Planned: the writer's use of it, with the usage step ([plan](../plan.md) step 2), and the generator that writes it from the table.

## Consequences

- The writer can refuse a meter that an action does not declare, from a signed document, before the table's format is fixed.
- sluis adds `action_meters` to the catalogue it signs when it emits usage. A catalogue that sluis signs today stays valid and carries no usage.
- The meters of an action are written in two places until the generator moves: the emitter's rows and the catalogue. The installation's check that the catalogue matches the table ([action table](../reference/action-table-and-catalogue.md#the-table)) covers them once the generator writes both.
- A field of `v1alpha1` is added. Field numbers 1 to 4 stay those of sluis's catalogue.

## Roads not taken

- **The full `table` now,** with each row's meters as the emitters take them. It would fix the table's format before its generator moves, which [0023](0023-the-fields-of-the-configuration-kinds.md) left open.
- **Only the `Meter` documents, with no check by action.** No config change, but an action could carry any declared meter, and REQ-AUDIT-109 would stay unmet.
- **Unit and kind in each entry of `action_meters`.** It would declare a meter twice, and the two declarations could disagree.
- **A check across documents in the loader,** refusing a catalogue that names a meter no `Meter` document declares. It would force the order in which the two documents are published, and a catalogue could not be applied until its meters were.
