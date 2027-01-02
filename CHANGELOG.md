# Changelog

One version for the whole repository ([record 0016](docs/decisions/0016-distribution-and-the-lambda-shape.md)): every release tags every Go library at the new version and carries the Rust crates at the same version, and each section says which libraries changed. `just release-prepare X.Y.Z` writes the section; [docs/release.md](docs/release.md) is the checklist. The versions start at 0.17.0, above the tags of the archived module.

<!-- release-prepare: new sections go below this line -->

## v0.37.0 - 2027-01-02

One version for the whole repository: every library is tagged 0.37.0, changed or not.

Libraries that changed since v0.36.0:
- `config`
- `emitter`
- `receiver`
- `seal`
- `writer`

**A security repair in the key store, two commands for an operator, and images with a signed proof of origin. Update every instance of the seal host that shares a store in one go, not one by one, and read the steps first.**

### Upgrade

Do the steps in this order.

1. **Over DynamoDB, give `dynamodb:ConditionCheckItem` on the table of the wraps to the role of the seal host, before the update,** and to the role of `audit-seal rewrap`. `audit-seal open` writes nothing there and does not need it. The other rights stay.
2. **Update every instance that shares a store in one go,** every replica of the seal host of an installation: do not roll them one by one. An earlier one can still write over a key.
3. **Move atoom to v0.48.0 in the same step** if your program uses it too, and read what atoom asks of you in its releases 0.46.0 to 0.48.0. The transport port has the new call `Capabilities`, so a transport that you wrote yourself needs it. An `sqs.API` of your own (a wrapper or a fake) answers `SendMessage` with the message id and the MD5 of the body.
4. **Over SQS, a message is at most 196401 octets** by default (it was 196608).
5. **The SQS and NATS drivers of atoom refuse an emitter name that the queue cannot carry unchanged,** and a driver with a fixed name of that kind does not start. Check the names that you configure.
6. **Update a server before its callers.** A server on atoom v0.47.0 or later refuses a request with a field or an enum value that it does not know (`invalid_argument`, reason `unknown_name`); before, it left it aside. That holds for a transport driver, for example, and not for the seal port. The emitter block refuses such a request as before, as `unknown_field`, and now also a number that an enum of it does not have; `codec.IgnoreUnknown` does not change that. This release adds no field to a request, so the writer, the seal host and the emitters need no order among them for it. A caller of your own that sends a name the server does not have is now refused: look for one before you update the server.
7. **If your program opens the NATS connection of its emitter itself, add `natsgo.ReconnectBufSize(-1)`** (nats.go) to its options. Without it, a message that was handed over as the connection was lost can still be sent after the reconnect, and the driver logs one warning. With it, what your own code publishes on that connection fails at once while the connection is away, and you try it again. During a cut, a call of the emitter now answers at its deadline and not at once.

### Changes

- **The released images are attested:** `gh attestation verify oci://ghcr.io/truvity/audit/images/<program>:X.Y.Z -R truvity/audit` succeeds for the images of this release and later ones, not for older ones ([verify an image](docs/release.md#verify-an-image)).
- **The texts say what an unclear answer means** ([when a call ends without an answer](docs/reference/emitters.md#when-a-call-ends-without-an-answer)): the record may be stored, now or later, so the product sends the same event again with the same message id; a fact that is counted in `lost` may be stored too. The comments of the emitter contract say it (`emitter`); nothing changes in the calls.
- **The writer logs each sender once** (`writer`): at the first record of a sender that a process has stored, one `INFO` line with the sender name, the project and the scope ([log lines](docs/reference/telemetry-and-alerts.md#log-lines-of-audit-writer)).
- **A new Go module, `receiver`,** which the release tags as `receiver/vX.Y.Z` (record 0052). It is an internal start of `audit-receiver`: its settings and the checks at a start, its connection to the queue with the sending again, its call of the seal host for a pseudonym, the check of its action table against the project's `AuditCatalogue`, and its readiness and health port. There is no program, nothing listens and there is nothing to install.
- **The emitter block serves many callers** (record 0052): `emitterblock.Options.EmitterFor` returns the emitter of the caller, in place of `Options.Emitter`. A call with none is refused (reason `caller`). With it, an action of another component's row and a stored message of another component, product or scope are refused (reason `rule`), through `Emitter.CheckOwnAction` and `Emitter.SendOwnMessage`.
- **A host may require a message id for a use:** `Options.RequireMessageID` refuses a call with a usage part and no `message_id`, `BuildMessage` included.
- **Cases of many callers in the conformance kit** (`Target.Callers`, `CallerConfig`); the kit's table has a second component's action, `kit.other`.
- **The refusal reason `erased`** (record 0052): the pseudonym keys of the subject's tenant are erased, so `RefusalKindOf` (Go) and `refusal_kind` (Rust) give `row_wrong`. Only the planned `audit-receiver` refuses with it; a client without this version takes it as `row_waits`.
- Runbook [verify a log](docs/runbooks/verify-a-log.md#keep-a-checkpoint-for-the-next-run): keep the checkpoint of a good run and put it into the next copy, so that `audit-writer verify` refuses a log that was rewritten or cut back.
- **Two commands of an operator in `audit-seal`** ([record 0051](docs/decisions/0051-an-operator-opens-one-entry-or-wraps-the-keys-again-with-a-command-of-its-own.md)): `audit-seal open` opens one entry of a log, and `audit-seal rewrap` wraps the data keys again for the recipients of the reviewed settings. Each stores a record of who, what and why before it uses a key. `audit-seal operator-catalogue` prints the catalogue payload of the project that takes those records. The installation makes their two roles, the alert and the daily comparison ([the operator's commands](seal/README.md#the-operators-commands)). `rewrap` stops, and changes nothing, while an import of wrapped keys into the store is unfinished; with `--remove` it fails where the installation's own wrap of the first form does not open.
- **Documentation for users** in [docs/](docs/README.md): guides from install to upgrade, two [examples](docs/examples/a-record.md) whose commands and answers a test runs, a small example log to check, [every command and flag](docs/reference/commands.md), what is protected and what is not, and when not to use audit.
- **On atoom v0.48.0.** atoom v0.46.0, part of this step, fixes GHSA-8mqv-qf82-489v (medium) in `blocks/seal`. Every instance that shares a store is updated in one go; an earlier one can still write over a key.
  - **What it means for audit.** audit's pseudonym keys have the property the notice names: the caller names the generation. It touches `audit-seal` 0.31.0 to 0.36.0 where the host's wrapping key is the only recipient of a wrap (0.31.0 and 0.32.0 always, later releases when started with `--no-recovery-key`) and the host does not trust a stored wrap, for example after a wrong setting or a change by somebody who can write to the store. The host could then write a new pseudonym key over the old one, and the pseudonyms made later in that month no longer matched the earlier ones. Nobody learned a key.
  - **Now** the call is refused, `unavailable` with the reason `wrap`, and the item stays: that month gets no pseudonym until the setting is put right or the item is restored. Nothing has to be switched on.
  - **An earlier notice of atoom, GHSA-2h76-rph4-mrrm,** touches `audit-seal` 0.22.0 to 0.30.1: somebody who can write to the store of the wraps could plant keys that the seal host uses. audit 0.31.0 fixed it. An installation on one of those versions updates.
- **A message whose sending over NATS had failed is no longer sent after the connection comes back** (atoom v0.48.0). The NATS client kept it and sent it later. The NATS driver now waits for the connection and sends again until the deadline of the call, so a short cut costs time and no message. The writer's own connection, which also carries the consumption stream, keeps nothing either.
- **The refusal reason `importing`:** the seal host of the pseudonym key has an unfinished import of wrapped keys, so `RefusalKindOf` (Go) and `refusal_kind` (Rust) give `all_rows_wait`; a client without this version takes it as `row_waits`. The writer tries again and puts nothing into the quarantine. audit itself starts no import.

## v0.36.0 - 2027-01-02

One version for the whole repository: every library is tagged 0.36.0, changed or not.

Libraries that changed since v0.35.0:
- `emitter`
- `writer`

**A repair of the writer, a command that verifies a log, new addresses of the images, and ready pseudonyms. Update the writer: one of 0.23.0 to 0.35.0 can stop reading after its NATS login was refused twice in a row.** The images are at new addresses, so a deployment changes the address together with the version.

### Upgrade

- **Update the process that serves the emitter service first, then the product.** A serving process older than the field `pseudonym` refuses it as `unknown_field`. For this the writer needs no update (it takes such a record, which holds the pseudonym in the same place as before); update it all the same for the repair under Fixed, as the writer of 0.23.0 to 0.35.0 has the fault. A product that does not use the field needs no change in the service.
- **A subject with neither a value nor a pseudonym is now refused at the path `subject`.** Before, the path was `subject.value`.
- **Rust:** `Subject` has the new field `pseudonym`. A struct literal of `Subject` needs `..Subject::default()`.
- **The images have new addresses.** All artifacts of the organisation get one form of address, `<registry>/<owner>/<project>/images/<component>`.

  | Old | New |
  | --- | --- |
  | `ghcr.io/truvity/audit-config` | `ghcr.io/truvity/audit/images/audit-config` |
  | `ghcr.io/truvity/audit-seal` | `ghcr.io/truvity/audit/images/audit-seal` |
  | `ghcr.io/truvity/audit-writer` | `ghcr.io/truvity/audit/images/audit-writer` |

  Older versions stay at the old address and are not copied to the new one. If you pin or mirror an image by its address, change the address when you change the version.

### Added

- **`audit-writer verify` checks a log from a copy of its files** and the log's public verifier key, with no record opened and no cloud access: the `audit` log or a `usage` log, a writer under a lease included. It is the form of [`audit verify`](docs/reference/audit-verify.md) until the program `audit` exists. [The runbook](docs/runbooks/verify-a-log.md) gives the recipe: copy the checkpoints first and then the tiles, so that a log that is being written verifies too.
- **A caller may send a ready pseudonym in place of a person's identifier** ([record 0054](docs/decisions/0054-a-caller-may-replace-a-persons-identifier-itself.md)): `Subject.Pseudonym` in Go, `Subject::pseudonym` in Rust, `pseudonym` in the emitter service. It is written into the record as it is, no key host is asked, and an emitter without one serves it. An event carries the value or the pseudonym, never both and never none, and the month of a pseudonym is held to the time of the record.
- **The way to make a pseudonym is public:** `PseudonymInput` and `FormatPseudonym` in Go, `pseudonym_input` and `format_pseudonym` in Rust, and test values in [`pseudonym-vectors.json`](emitter/vectors/pseudonym-vectors.json).
- **A case in the conformance kit:** a ready pseudonym.

### Fixed

- **The writer no longer stops reading after a NATS login was refused for a while.** The same authentication error twice in a row, such as while a login that had ended was renewed, closed the writer's connection for ever while the process stayed up and read nothing; now it keeps trying until the login is good, and a connection that is closed for ever all the same ends the writer with an error.

## v0.35.0 - 2027-01-01

One version for the whole repository: every library is tagged 0.35.0, changed or not.

Libraries that changed since v0.34.0:
- `emitter`
- `writer`

**New fields of an event, and a repair for `lost`. Update the writer before the products.** Most users need no change of code. Two cases do: a product object with a member named `caller_lost`, and Rust code that builds an `Event` field by field or sets a `correlation_id`.

### Upgrade

- **Update in this order: the writer, then the process that serves the emitter service, then the product.** A serving process older than the fields `release`, `caller_lost` and `correlation_id` refuses them as `unknown_field`, and an older writer refuses a record with `caller_lost`. A product that uses none of them needs no change.
- **Update the writer first** also for `lost`: the emitters now send a record whose `lost` the action's schema does not name, and an older writer still holds such a record to the schema and puts it into quarantine, where before the emitter refused the call.
- **Going back is the reverse order:** the product first, then the serving process, the writer last, because an older writer refuses a record that holds `caller_lost`, or a `lost` that the schema does not name.
- **The member `caller_lost` of a product object is reserved.** An event that sets it is refused.
- **Rust:** `Event` has the new fields `release` and `caller_lost`. A struct literal of `Event` needs `..Event::default()`.
- **Rust: a `correlation_id` of an event that is not 1 to 64 of `A-Z`, `a-z`, `0-9`, `_`, `-` is now refused** (`invalid_argument`, path `correlation_id`). It was dropped without a word. An empty one now means none, so the id of the call is taken; it used to leave the record without one. The id of the call is dropped as before.

### Added

- **An event may name the release that did its action** (record 0052): `Event.Release` in Go, `Event::release` in Rust, `release` in the emitter service. Empty, the configured release is used. A host may configure an emitter with none on purpose (`Config.NoRelease`, `Emitter::new_without_release`).
- **A caller's own count of lost facts** (record 0052): `Event.CallerLost`, `Event::caller_lost`, `caller_lost`, written into the record as `caller_lost` beside `lost`. No catalogue changes. `Message` refuses it.
- **The kind of a refusal, for a product with stored rows:** [`refusal-kind-vectors.json`](emitter/vectors/refusal-kind-vectors.json), with `RefusalKindOf` in Go and `refusal_kind` in Rust.
- **An event may name its correlation id** in Go (`Event.CorrelationID`) and in the emitter service (`correlation_id`), as it could in Rust. It wins over the id of the call.
- **Three cases in the conformance kit:** the release of an event, a caller's count, and a correlation id.

### Fixed

- **A schema that does not name `lost` takes it.** `lost` is checked and set aside before the record is held to the action's schema, as `original_id` and `caller_lost` are. Before, one lost best-effort fact made every following record of that tenant fail against a closed product object that did not declare `lost`. A schema that declares it keeps working.

### Changed

- **`original_id` may also name a row whose content a person had to correct,** not only a row that was too old to send.

## v0.34.0 - 2027-01-01

One version for the whole repository: every library is tagged 0.34.0, changed or not.

Libraries that changed since v0.33.0:
- `config`
- `emitter`
- `seal`
- `writer`

**On atoom v0.45.0. Breaking for a product that sends stored messages (an outbox), and in Rust for code that builds an `Event` field by field.** Everybody else takes this release with no change of code.

### Upgrade (breaking)

- **Move atoom to v0.45.0 in the same step** if your program uses it too.
- **Update in this order: the writer, then the process that serves the emitter service, then the product.** An older writer refuses a repair, and an older helper answers `unknown_field` to `original_id`.
- **A product with an outbox: handle the new refusal.** `SendMessage` (Go) and `send_message` (Rust) refuse a message whose id is more than 13 days old: `failed_precondition`, reason `too_old`, path `message_id.time`. Before, the transport took it and the writer put it into quarantine after 14 days. Keep the row, mark it and raise an alert, until a person repairs it or writes it off. Rows that were sent can be sent again for 13 days.
- **The member `original_id` of a product object is reserved.** An event that sets it is refused.
- **Rust:** `Event` and `UsageInput` have the new field `original_id`. A struct literal of `Event` needs `..Event::default()`.
- **An installation: check the files that hold a token or a password.** One line end is cut and nothing else. A file with a blank line is refused, and a space at an end is now a part of the secret.

### Added

- **A repair names the message that it stands for** ([record 0050](docs/decisions/0050-when-a-product-may-use-an-outbox.md)): `Event.OriginalID` in Go, `Event::original_id` in Rust, `original_id` in the emitter service. It is the id of the row that was too old to send. It is written into the record and into each usage event, so that a reader does not count a use twice. A catalogue needs no change.
- **A product can check the names of its usage before it sends them:** `ValidCustomerID` (for `organization_id` too), `ValidProductID`, `ValidMeter` and `ValidUnit` in Go; `valid_customer_id`, `valid_product_id`, `valid_meter` and `valid_unit` in Rust. They are the emitter's own checks.
- **Two cases in the conformance kit:** a message that is too old, and a repair.

### Changed

- **`audit-seal serve --token-max-lifetime 0`** means the default. It was refused before.

## v0.33.0 - 2027-01-01

One version for the whole repository: every library is tagged 0.33.0, changed or not.

Libraries that changed since v0.32.0:
- `config`
- `emitter`
- `seal`
- `writer`

**Breaking for everybody who installs audit, and for a product that uses names or tenants outside the forms below.** One seal host now serves all projects of an installation, a tenant that left stays erased, and every data key can have a recovery key.

**Not in this release:** a way to take the wraps out of their store and bring them back, and a tried restore. Keep no production record before both are there.

### Upgrade (breaking)

**Who installs audit**

- **Start with a new log and a new store of wraps.** `--installation` is part of every wrap's key derivation. It now names the whole installation and not one project, so a host with a new name does not open what it sealed under the old one.
- **Set the seal host's flags:**

  | Flag of `audit-seal serve` | Now |
  |---|---|
  | `--installation NAME` | one name for the installation, such as `prod-example`, the same on every replica |
  | `--scope SCOPE` | new, required: the scope that the `AuditLog` documents name |
  | `--caller` | `UID=ROLE:PROJECT` or `sa:<namespace>/<name>=ROLE:PROJECT`: each caller acts for one project |
  | `--pseudonym-label PROJECT=LABEL` | new, required for each project with an emitter |
  | `--config-dir` or `--source-appconfig` | new, exactly one: where the `AuditErasure` document is |
  | `--recovery-key FILE` or `--no-recovery-key` | new, one of them. Without a recovery key a lost wrapping key loses every record, so `--no-recovery-key` is for test installations only |
  | `--token-audience` | `audit-seal.<installation>`, on the host and in the callers' projected tokens |

- **Write an `AuditErasure` document.** The seal host does not start without one. While no tenant has left, it lists none. `audit-config render --kind AuditErasure` checks it, and `--previous` refuses a later one that drops a line.
- **An `AuditLog` names one product: its own project.** A writer does not start on any other list.
- **Install the new alert** `AuditErasedTenantRefused`. It means that a product still sends for a tenant that left, or that the list is wrong and records are being lost.

**A product**

- **Check the names of your usage events.** A name outside its form is refused. [`emitter/vectors/usage-names.json`](emitter/vectors/usage-names.json) holds values to test with.

  | Name | Form |
  |---|---|
  | meter | `^[a-z][a-z0-9_.-]{0,63}$` |
  | `unit` | `^[a-z][a-z0-9_]{0,31}$` |
  | `product_id` | `^[a-z][a-z0-9-]{0,62}$` |
  | `customer_id`, `organization_id` | 1 to 128 of `A-Z`, `a-z`, `0-9` and `._:+=@~*-`; no `/` |

- **A subject's tenant must be a tenant id,** as the tenant of the event already must. An empty one is allowed.
- **Do not compare the path of a refusal with an old value.** It is dotted (`unmapped.example.*`), and it ends with `*` at the first name that is not declared. In Go this is `SchemaError.Path` too.
- **Rust:** `Event` has the new field `occurred_at`. A struct literal needs `..Event::default()`.
- **A product that uses the emitter service: update the helper before the client.** The service refuses a request that holds a field it does not know (`invalid_argument`, reason `unknown_field`), at any depth, in the binary form and in JSON. `occurred_at` therefore needs a helper of 0.33.0 or later.
- **The conformance kit** expects the new paths and the refusal of an unknown field. Update it together with the library. Give `Target.HTTP` and `Target.URL` as well, or it cannot check JSON, and says so.

### Added

- **The time of an action.** An event may say when its action occurred: `Event.OccurredAt` in Go, `Event::occurred_at` in Rust, `occurred_at` in the emitter block. It needs a message id of the caller, and may be up to 13 days old.
- **Recovery keys,** at most 8. Every data key is wrapped for each of them too. `audit-seal wrapping-key` prints the public key that a restore needs.
- **Limits for each caller of the seal host:** `--caller-calls-per-second` and `--caller-new-keys-per-hour`.
- **`audit-writer try` judges erased tenants** when `audit-erasure.json` is among the documents.

### Fixed

- **No refusal of an emitter shows a member name that the product put into its record,** unless the schema declares it.
- **Go and Rust give the same path** for a record that fits no branch of an `anyOf`.

## v0.32.0 - 2027-01-01

One version for the whole repository: every library is tagged 0.32.0, changed or not.

Libraries that changed since v0.31.0:
- `config`
- `emitter`
- `seal`
- `writer`

**Breaking for a product whose names no writer could accept: its emitter now refuses them, at the start or at the call.** Every product with correct names takes this release with no change.

### Upgrade (breaking)

- **Check four values before you update a product,** in Go and in Rust. An emitter with a wrong one does not start any more. Until now the emitter started, and the writer put its records into quarantine.

  | Value | Form |
  |---|---|
  | release | a semantic version, `MAJOR.MINOR.PATCH`, without a `v` |
  | product | 1 to 64 of `a-z`, `0-9`, `.`, `_`, `-`, starting with a letter or digit |
  | scope | 1 to 64 letters, digits, `.`, `_`, `-`, starting with a letter or digit |
  | `<component>@<scope>` | at most 255 bytes |

- **Check the tenants that a product names.** A call with a tenant that is not a tenant id is refused: 1 to 128 of `a-z`, `0-9`, `.`, `_`, `-`, and not `.`, `..` or `-`. An empty tenant is allowed, as before. Where a call of the product depends on its record, that call then fails.
- **An action table with a name that no catalogue can hold is refused.**
- **A message that is built already is still sent.** `SendMessage` does not check these forms, so an outbox can be emptied.
- **A program that compares the paths of refusals** in the writer's log or in a quarantine report will see `*` or `record` in some of them: see Changed.

### Added

- **`SenderName(component, scope)` and `Emitter.SenderName()` in Go, `sender_name` in Rust:** the name that a host must give to its transport driver. The writer refuses a record whose actor is another name.
- **`audit-writer try`.** It judges messages by the checks of the running writer, for a product's own CI, in any language. It stores nothing and says so in every answer, and it takes no setting of a bucket, a key service, a lease store or a queue. See [the writer's README](writer/README.md#audit-writer-try).

### Changed

- **The path of a refusal for a schema holds only names that the schema declares,** and positions in lists. A name that the schema leaves free is shown as `*` and ends the path. A path that cannot be told is `record`.

### Fixed

- **The usage text of `audit-seal serve`** no longer holds a panic message.

## v0.31.0 - 2027-01-01

One version for the whole repository: every library is tagged 0.31.0, changed or not.

Libraries that changed since v0.30.1:
- `config`
- `emitter`
- `seal`
- `writer`

**Breaking for an installation of `audit-seal`: it writes and opens proven wraps alone, and it protects its memory or does not start.** See the Upgrade below. Nothing changes in the Go and Rust interfaces of audit itself. A program that also uses atoom moves it to v0.44.0 in the same step.

**atoom v0.44.0 is a security fix: please update.**

### Upgrade (breaking)

- **A wrap of the older form is never opened.** `audit-seal` of this release does not open a data key that an earlier release wrapped, and no flag changes that. Start with an empty wraps table. An installation that has records it must still read stays at v0.30.1 until it has read them.
- **Never run a seal host of an earlier release beside one of this release on the same wraps table.**
- **`audit-seal serve` needs memory that is not swapped out.** In a container without the right to lock memory it starts when the node has no swap, or when the pod's cgroup allows none. On a machine with swap, start it with an unlimited locked memory (`ulimit -l unlimited`, or `LimitMEMLOCK=infinity` in a systemd unit). The line `audit-seal is protected` names the way it found (`memory_path`).
- **Not for production records yet.** A production seal host needs a recovery key first ([record 0045](docs/decisions/0045-every-data-key-has-a-recovery-key.md)), and this release has no setting for one. Use it with records that may be thrown away.
- **One writer serves one product.** The project in the writer's settings and documents must equal the product name in the records. This is not new; the pages say it now.

### Security

- **atoom v0.44.0 in every Go module and in the Rust emitter** (was v0.27.1).
- **Proven wraps.** A wrap says which seal host made it. Somebody who can write to the wraps table, and nothing else, cannot plant a data key of their own there.
- **`audit-seal` protects its memory before it opens a key:** no core file, no reading by another process of the same user, no debug page, no swap. It does not start when a step fails, and it stops if swap appears later.

### Changed

- **The writer no longer compares the release in a record with the release of the catalogue** ([record 0043](docs/decisions/0043-the-writer-does-not-compare-releases.md)). It judges a record by its action and its schema, so an older or newer release of a product does not send records to quarantine while it rolls out. A release that is not a semantic version is still refused, with the reason `release`.

### Added

- **Alert rules to load before the first message**, in `deploy/alerts/`: for the writer's log, the seal host's log, the queue and the writer itself. Among others they report a refused message, a message that no transport driver wrote, a stream that fills up, a wrap that did not prove its maker, and a writer that is gone. The [telemetry reference](docs/reference/telemetry-and-alerts.md) lists them.
- **A runbook for a queue of 14 days** and the outbox in [the outage runbook](docs/runbooks/writer-or-witness-outage.md).
- **The bytes of an entry, with fixed examples**, in [the record format](docs/reference/record-format.md), for somebody who writes a reader of their own.
- **Records [0044](docs/decisions/0044-the-consumption-stream-goes-when-the-reader-gives-usage-totals.md) and [0045](docs/decisions/0045-every-data-key-has-a-recovery-key.md)**: decided, not built in this release.

## v0.30.1 - 2026-12-25

One version for the whole repository: every library is tagged 0.30.1, changed or not.

Libraries that changed since v0.30.0:
- `config`
- `emitter`
- `seal`
- `writer`

Not breaking. A deployment of `audit-seal` whose callers send JSON should take this release for the first fix below.

### Fixed

- **A JSON request that cannot be read is no longer repeated in the answer.** `audit-seal` and the handler of `emitter/emitterblock` returned the value they could not read, which may be personal data, in the error to the caller that sent it. The error now holds no value of the request. Binary Protobuf requests were never affected. A caller that logs such errors should check its own logs.

### Changed

- **atoom v0.27.1 in every Go module and in the Rust emitter** (was v0.24.0).
- **Every write to S3 carries a SHA-256 checksum**, which a bucket with a default Object Lock retention needs. This was not run against a real bucket with Object Lock. A writer with an external blob driver (`--blob-socket`) needs that driver at atoom v0.27.0 or later too.
- **A denial by AWS KMS is reported by atoom's key driver as `permission_denied`** (was `internal`), with its own log line.

## v0.30.0 - 2026-12-24

One version for the whole repository: every library is tagged 0.30.0, changed or not.

Libraries that changed since v0.29.0:
- `config`
- `emitter`
- `seal`
- `writer`

**Breaking: every library takes atoom v0.24.0 under its new names, and the Rust crates need rustc 1.100.1.** A program that also uses atoom itself moves both in one step. See the Upgrade below.

### Upgrade (breaking)

- **Go.** atoom's modules are `atoom.id/<dir>` (they were `github.com/truvity/atoom/<dir>`); audit's own module paths do not change. A program that uses audit and atoom itself replaces `github.com/truvity/atoom/` with `atoom.id/` in its `go.mod` and imports, and moves to atoom v0.24.0 or later, in the same change that takes this release: a program that holds atoom under both paths stops at start because a proto file is already registered. So does every other library in that program that uses atoom.
- **Rust.** The atoom crates come from `https://atoom.id/git` at v0.24.0. A consumer that names an atoom crate itself takes that address and tag too, or it holds two copies whose types do not match.
- **Rust toolchain.** The minimum is rustc 1.100.1 (it was 1.99.1), as atoom's is.
- **The Rust emitter links a TLS stack.** `atoom-socket` now depends on `rustls` over `aws-lc-rs`, so a build of `audit-emitter` compiles C code (`aws-lc-sys`) and needs a C compiler.

### Changed

- **atoom v0.24.0 in every Go module** (was v0.21.0) **and in the Rust emitter** (was v0.13.0). What a release of atoom between these changes for an operator is in [atoom's changelog](https://github.com/truvity/atoom/blob/master/CHANGELOG.md): among others, both strict JSON readers now refuse a number too large for a 64-bit float.

### Added

- **A PostgreSQL lease store, `--lease-store postgres`.** The writer's lease can live in a product's own PostgreSQL, through atoom's `store/postgres` linked in the process. `--lease-postgres-dsn-file` names the file of the libpq connection string (read once, never printed), `--lease-postgres-password-file` a password file read again at each new connection, and `--lease-postgres-schema` the schema (`atoom_store` by default). The deployment makes the tables with atoom's `postgres create-schema`; the writer checks at the start and at `check` that fsync is on, the server is a primary and the tables are of the driver's version, and does not start otherwise.
  - **The connection string must say `sslmode=verify-full`** on every host it names. Anything that does not verify the server's certificate and name is refused at the start as a usage error.
  - **`PG*` environment variables are ignored.** The writer removes them before it connects and logs their names, so only the flags and their files configure the lease.

### Fixed

- **A refused message larger than one seal is quarantined whole, in parts.** The seal block seals at most 1 MiB in one call, so the writer could not seal a refused message over 1 MiB: the seal host refused it, the batch was given back and delivered again, and the log stopped. The writer now cuts such a message into parts of 1 MiB, the last one shorter, and seals part `n` at the address of the message followed by `/<n>`. Each part's envelope is written once to `quarantine/parts/<sha384>/<n>`, and the report at `quarantine/<sha384>`, written last, lists the parts in order with the size and the SHA-384 of each. Joined in order, the parts are the message, whose size and SHA-384 the report holds. A message of 1 MiB or less is quarantined as before, in the report's member `sealed`. Every object stays near one seal's size, so no blob driver's request limit refuses it.

## v0.29.0 - 2026-12-18

One version for the whole repository: every library is tagged 0.29.0, changed or not.

A minor release that moves every Go module to atoom v0.21.0, a breaking minor of atoom. Read the first item before upgrading a deployment: a blob driver beside the writer needs a read limit that fits an entry bundle.

Libraries that changed since v0.28.0:
- `config`
- `emitter`
- `seal`
- `writer`

### Changed

- **atoom v0.21.0 in every Go module** (was v0.13.0 to v0.18.0). It is a breaking minor of atoom that hardens its sockets and its blob and store drivers; what reaches an operator of audit is below. The `signed` module of atoom is gone, and nothing here required it.
  - **The seal host reads at most 4 MiB of a request** on its socket and on its network listener, and answers a larger one `resource_exhausted`. The limit is named in the host now (`seal.RequestMax`), so a later default of atoom does not move it. A record or a usage event is at most 16 KiB.
  - **The network listener closes a connection that has had no request in flight for 2 minutes, and one that sends nothing within 10 seconds of its handshake.** The writer's client dials again at its next call.
  - **A blob driver beside the writer (`--blob-socket`) needs a read limit of its own that fits an entry bundle.** atoom's servers read 4 MiB of a request unless told otherwise, and a full bundle of 256 entries can be larger (up to 16 MiB when every entry is at its largest). `blob/s3`'s thin main sets 64 MiB; give any other driver at least 17 MiB. The driver in the writer's process (`--blob-s3`) has no such limit.
  - **A blob path has at most 32 segments.** The deepest path the writer makes has 12, which leaves 20 for `--blob-s3-prefix`.
  - **A missing bucket is an unavailable store, not an empty one.** The writer used to see it as a store with no log; it now stops with the failure and starts no log on it.
- **The writer reads an object back when a blob write has an unknown outcome.** atoom's S3 driver makes one attempt at a conditional write, and any failure that is not S3's own refusal of the condition is `unavailable`. The writer reads the object back: it holds the bytes that were sent, so the write was made and the batch goes on; it holds another writer's bytes or another entity tag, so it is the fence; it is as it was, so the failure stands. Before, a write that was made and whose answer was lost stopped the writer, which started again and read its own state.
- **The lease holder does not take a refused renewal for another replica's write when it cannot read the lease item.** It tries again at the next renewal, and ends its hold only when another owner's item is read, or when no renewal has been confirmed for two thirds of the lease. With atoom's DynamoDB store, a write whose outcome is unknown is `unavailable`, never `aborted`, so a refusal is another writer's.

## v0.28.0 - 2026-12-18

One version for the whole repository: every library is tagged 0.28.0, changed or not.

Libraries that changed since v0.27.0:
- `config`
- `emitter`
- `seal`
- `writer`

### Added

- **A seal host accepts workload tokens from a configured list of issuers** ([0038](docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)). `audit-seal serve --listen` takes `--issuer` (repeatable) in place of `--token-issuer`: each entry names its label, its `iss`, the algorithms it signs with (`RS256`, `ES256`, `ES384`; no default), and optionally the token types, a maximum lifetime (at most 1h), the clock skew and its key set (`jwks-url`, with its CA and bearer file). `--issuer-subject LABEL:SUBJECT=CANONICAL` maps a token's `sub` to the caller's canonical workload name, and `--self` names the seal host's own. The key sets are read through atoom's shared remote-JWKS verifier (`socket` v0.18.0).
  - A Kubernetes subject must be `system:serviceaccount:<namespace>:<name>`, not the `default` ServiceAccount, and its namespace and name must be the ones of its canonical name. The cluster part of the name binds to the token's issuer.
  - A subject whose namespace and ServiceAccount are the seal host's own is refused in any cluster: no seal host calls another.
  - One `jwks-url` serves one issuer; the same key set given twice is refused.
  - `/readyz` is ready while an issuer that vouches for the writer has keys. An issuer of emitters alone being down does not make a replica unready.
  - A verified token of an unlisted subject is logged at Debug.
- **A gate's refusal of a caller it could not verify** ([0039](docs/decisions/0039-the-receiving-gate-records-the-verified-caller.md), [0042](docs/decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md)). The Go and Rust emitters write it with the actor `unknown`, type 0, from `Event.UnverifiedCaller` / `unverified_caller`. They refuse it with a verified caller, off class 6003 API Activity, or with any status but Failure. The writer accepts it only from an emitter on `--workload-emitters`, on that class and status; every other unknown actor is still rejected with the reason `emitter`.

### Changed

- **The Rust `Event` has a new public field, `unverified_caller`.** A struct literal that names every field needs `..Default::default()`. The zero value changes nothing.
- **atoom `common` and `socket` v0.18.0** in `config`, `emitter` and `writer`.

### Documentation

- **[Record 0042](docs/decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md)** is accepted: a gate refusal has nine closed reasons, "the gate could not check" is one of them, and a refusal after the caller verified names it as type 4. It partly supersedes 0039.
- **Record 0038** is built. Its requirements are REQ-AUDIT-279 to 285; the plan, the seal README and the configuration reference describe the issuer list. Record 0031 has a status note on its build.


## v0.27.0 - 2026-12-17

One version for the whole repository: every library is tagged 0.27.0, changed or not.

Libraries that changed since v0.26.0:
- `config`
- `emitter`
- `writer`

### Changed (breaking)

- **Configuration documents are plain, not signed** ([0041](docs/decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)). A document is one JSON object with the members `kind`, `seq` and `payload`, and no other; the payload is unchanged. The loader refuses a missing or malformed document, a kind other than the one asked for, a `seq` lower than the one in force, and the same `seq` with another payload; a failed reload keeps the last good set. The file source reads `<kind>.json`. A document is trusted because only the principals that may write its source can change it, after a review; an `AuditLog` is written by the owner alone. To move: write each document as `{"kind": …, "seq": …, "payload": …}` with `audit-config render --out`, and drop the signing step.
- **`audit-config render`** checks a payload and, with `--out`, writes the plain document; with `--document`, `--in` is a plain document, which it checks and writes nothing.

### Removed (breaking)

- **`audit-writer --publisher-pins`** and the pins file, with its mode and owner checks.
- **The publisher and co-signer checks** of the loader.
- **`audit-config sign` and `audit-config verify`.**
- REQ-AUDIT-209, 225, 226, 230, 269, 270 and 271 are withdrawn, replaced by REQ-AUDIT-278. The sealing of records is unchanged.

### Added

- **A verified workload caller as the actor** ([0038](docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)). A caller that a gate or a seal host verified is written as the actor: `actor.user.uid` is its canonical workload name and `actor.user.type_id` is 4 (workload or client). The Go and Rust emitters take it as `Event.VerifiedCaller` / `verified_caller` and hold it to its strict form; the issuer is an optional member of the product object that the table declares.
- **`audit-writer --workload-emitters`** (`<component>@<scope>`, the writer's own scope). The writer accepts a type 4 actor only from an emitter on this list; the default list is empty, which refuses every such record with the reason `emitter`.

### Documentation

- **[Record 0041](docs/decisions/0041-configuration-is-trusted-by-who-may-write-it-not-by-a-signature.md)** is accepted and built. It partly supersedes 0015, 0020 and 0032, and supersedes 0027; their Status lines say so. The threat model, the config kinds, the glossary, the plan and the READMEs describe the plain form.
- **[Record 0037](docs/decisions/0037-one-shared-audit-installation-for-each-vendor-and-customer.md)** is accepted: one shared audit installation for each vendor and customer, with the PostgreSQL lease store as a prerequisite. No build yet.


## v0.26.0 - 2026-12-15

One version for the whole repository: every library is tagged 0.26.0, changed or not.

Libraries that changed since v0.25.2:
- `emitter`

### Added

- **The emitter is a block** ([0040](docs/decisions/0040-the-emitter-is-a-block.md)). A process that is not in Go can now emit through a Go process that serves the emitter on a UNIX socket, beside the product. New in the `emitter` module:
  - **The contract** `audit.emitter.v1alpha1.EmitterService` (`emitter/proto`, generated Go code committed in `emitter/gen`, made by `just gen`; `emitter/proto` joins the buf module list): one RPC for each call of the library, `Emit`, `EmitRequired`, `EmitBlocking`, `EmitBlockingBestEffort`, `BuildMessage` and `SendMessage`. The event mirrors `emitter.Event` field for field and adds no meaning. No request carries an identity: the caller is the socket guard's.
  - **The handler** `emitter/emitterblock`: a thin mapping onto the Go emitter that asks the host's rules before every call (`AllowAll` for a sidecar behind the guard), passes the emitter's refusals through unchanged with their code, reason and field path, and adds a short closed list of its own (`rule`, `upstream`, `canceled`, `deadline`, `internal`). No text of a cause reaches the caller.
  - **The kit** `emitter/conformance`: the cases that the handler, and any other implementation of the service, must pass. It holds the service to the library: a call through the service must send the same bytes as the library and refuse with the same code, reason and path. The repository runs it in-process and over a UNIX socket.
  - **The table file and its loader.** An action table has a file form, one JSON document of rows and schemas, and `emitterblock.LoadTable` and `ParseTable` read it strictly (an unknown member, a repeated key, another version, a word that is not the table's own, data after the document and a file over 8 MiB are refused). A sidecar loads it once, at its start.
  - The page is [emitter block](docs/reference/emitter-block.md), and the emitter README says how to use the emitter from a process that is not in Go. The Rust crate stays a library, and the process that serves the contract is not in this repository. REQ-AUDIT-012 is withdrawn and replaced by REQ-AUDIT-277: the emitter is the library inside each application, or the same library behind the emitter block in a sidecar of that application's pod.

### Changed

- **The `emitter` module requires `github.com/truvity/atoom/socket v0.13.0`** (and `golang.org/x/sys` indirectly), for the peer of a socket in the host's rules, and carries `protoc-gen-connect-go` as a Go tool for `just gen`. No change to the library's own API.

### Documentation

- **[Record 0038](docs/decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md).** A seal host accepts workload tokens from a configured list of issuers, each with its own list of canonical workload names and only the seal host's own audience. A verified caller is recorded by name, with the issuer in an optional member. It is accepted, a design with no build yet, and partly supersedes 0031, 0002 and 0013, whose Status lines now say so.
- **[Record 0039](docs/decisions/0039-the-receiving-gate-records-the-verified-caller.md).** The gate that accepts a workload token records the verified caller (issuer, canonical name, audience and token id), and every refusal, since no issuer of ours exists to record a mint. It is accepted, a design with no build yet.
- **Status lines.** The Status line of 0038 points at the Status lines it changed, and the decisions README gains the rows of 0038, 0039 and 0040 and of the records they change.


## v0.25.2 - 2026-12-12

One version for the whole repository: every library is tagged 0.25.2, changed or not.

Libraries that changed since v0.25.1:
- no library changed (the release re-tags every library at the new version)


## 0.25.1 - 2026-12-11

One version for the whole repository: every library is tagged 0.25.1, changed or not.

Libraries that changed since v0.25.0:
- `config`
- `emitter`
- `seal`
- `writer`

### Changed

- **Go toolchain 1.27.5.** Every Go module moves from `toolchain go1.27.4` to `go1.27.5`, which carries the standard-library security fixes GO-2026-7038, GO-2026-7049, GO-2026-7051 and GO-2026-7052 (`encoding/json`, `net/http`, `net/http/internal/http2`). No code changes.

### Documentation

- **The usage and quota state.** The README, the plan and the reference pages say what is built as of 0.25.0 (the latest release is named, the decision records run to 0035). Quota is a library over atoom's store port that a product runs, and it never reads usage. The glossary gains the ids: event id, idempotency key, message id and operation id. The emitter README's pin example names the current tag, and internal decision ids are removed from the docs.
- **[Record 0035](docs/decisions/0035-the-message-id-is-made-when-the-message-is-built.md).** The message id is made when the message is built: for the required call when the operation begins, for an outbox when the action the message records takes place, never at an earlier reservation. Behaviour and the two-minute rule are unchanged. The emitters reference and the emitter README say so.

## 0.25.0 - 2026-12-10

One version for the whole repository: every library is tagged 0.25.0, changed or not.

Libraries that changed since v0.24.0:
- `emitter`
- `writer`

### Added

- **A caller may supply the message id** ([0034](docs/decisions/0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)). `Event.MessageID` in Go and `Event.message_id` in Rust: a UUIDv7 in the canonical lower-case form, used as `metadata.uid` and as the prefix of each usage event. A product that retries an operation passes the id of the first attempt, so the writer stores the fact once. The emitter refuses an id that is not a UUIDv7, or whose time is more than two minutes from its own clock (the writer's own bound), with `failed_precondition`, reason `message_id`, and path `message_id` or `message_id.time`. Without an id the emitter makes a fresh UUIDv7 as before. **`SendMessage` (Go) and `send_message` (Rust) send a message that was built earlier**, for the relay of an outbox: the product builds the whole message at the time of the action (`Message`), stores the id and the bytes with the action, and the relay sends them unchanged, blocking, under the same id, minutes or hours later. The call checks the frame and not the clock, so the two-minute rule between the id and the record holds and the writer takes the message as late until its stale window of 14 days. New exports: `ParseUUIDv7`, `CheckMessageID` and `MessageIDSkew` (Go), `parse_uuid_v7`, `check_message_id` and `MESSAGE_ID_SKEW_MS` (Rust). New shared vectors: `emitter/vectors/message-id-vectors.json`. REQ-AUDIT-272.
- **The consumption stream** ([0033](docs/decisions/0033-the-writer-republishes-accepted-usage-on-a-consumption-stream.md)), off by default. `audit-writer` takes `--usage-nats-stream` with `--usage-nats-subject` (on the connection of `--transport-nats`; the deployment makes the stream), or `--usage-socket`. It then republishes each usage event of a message it stored, in clear and as built, under the event id as the message id (`Nats-Msg-Id` on NATS), after the state and the checkpoints and before the acknowledgement. A stream that does not take an event stops the acknowledgement. The state gains the optional field `usage_to_publish`, the ids of stored messages that still owe a publication, so that a crash loses nothing. REQ-AUDIT-273 to 276.
- **Records 0033 and 0034.** 0033 decides the consumption stream: the writer republishes accepted usage events in clear after the state put, for billing exports and a product's own totals; quota counters never read it and nothing corrects them. 0034 decides that a product's quota admission is truvity/quota's and not audit's, that a product whose effect cannot be undone may record after it through an outbox with a fixed id, and amends 0001 and 0006 by their Status lines. REQ-AUDIT-273 to 276.

### Changed

- **The Rust `Event` has a new field,** `message_id`. A struct literal of `Event` needs `..Event::default()`.
- **Cargo.lock** moves off the serde_json versions named by RUSTSEC-2026-0649, RUSTSEC-2026-0650 and RUSTSEC-2026-0659 and off yanked serde, serde_core, serde_derive and pin-project-lite releases.
- The emitter README's pin example names the current tag. The Status lines of 0006 and 0007 say what is built.


## 0.24.0 - 2026-12-01

One version for the whole repository: every library is tagged 0.24.0, changed or not.

Libraries that changed since v0.23.0:
- `config`
- `emitter`
- `seal`
- `writer`

Every Go module and the Rust crates move to atoom v0.13.0. The emitter leaves v0.9.0, so a host that links both the emitter and atoom carries one atoom. 0.13.0's breaking changes do not reach audit, and the lease and wraps tables need the same DynamoDB actions as before.

### Added

- **`audit-seal` on the network** ([0031](docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). `audit-seal serve --listen` beside `--socket`, exactly one. It serves the seal port with atoom's `ServeTLS` (TLS 1.3, the certificate re-read as it is renewed). On every call it verifies a projected ServiceAccount token of the audience `audit-seal.<project>` against the cluster's key set. `--caller` takes `sa:<namespace>/<name>=ROLE`. A role for the seal host's own account (`--self`), for a default account or for a wildcard is refused at the start, and exactly one account is the writer. `--health-listen` serves `/livez` and `/readyz`, ready once the key set is in. A refused token is reported with the reason `token`, and a refused account with the reason `caller`.
- **The writer reaches the seal host on the network:** `--seal-url https://HOST:PORT` beside `--seal-socket`, exactly one, with `--seal-ca`, `--seal-token-file` and an optional `--seal-tls-server-name`. The token is read from its file at every call.
- **`audit-config`** ([0032](docs/decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). `render` checks a payload by the loader's rules and prints its kind, seq and SHA-384. `sign` builds the ES384 JWS in the general JSON serialisation, one signature per KMS key, and refuses to write a document that does not verify. `verify` makes the writer's checks of one document: the pins, the signatures with the co-signers, the seq and the payload's rules.
- **`config`:** `Decode`, the loader's checks of one payload.

### Changed

- **The writer's NATS consumer is receive-only.** The placeholder subject and emitter name are gone.

### Fixed

- **The lease:** a renewal whose reply was lost confirms the lease only when the item holds the very bytes it sent; each write carries its replica's number, so no two writes have the same bytes. A blob write that reaches the holder's stop point fails as a lost lease, so the holder becomes a standby instead of exiting.

### Planned, decided

- Every project's seal hosts share one KMS wrapping key per environment and keep their own store of wraps ([0032](docs/decisions/0032-an-installation-pins-a-config-publisher-and-an-owner-co-signing-key-and-shares-one-wrapping-key.md)). The owner co-signs `AuditLog` documents with the owner's own KMS key; a delivery pipeline takes the config publisher later, never the co-signer.
- The chart and the first deployment of the two pods stay planned (REQ-AUDIT-262 partial).


## 0.23.0 - 2026-11-30

One version for the whole repository: every library is tagged 0.23.0, changed or not.

Libraries that changed since v0.22.0:
- `config`
- `emitter`
- `seal`
- `writer`

The first release with programs: `audit-writer` and `audit-seal` ship as images (`ghcr.io/truvity/audit-writer`, `ghcr.io/truvity/audit-seal`, linux/amd64 and linux/arm64), tarballs and `.deb`/`.rpm` packages ([docs/release.md](docs/release.md)).

### Added

- **`audit-writer`**, the writer's program ([0020](docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md)). It has exactly one transport (in-process `transport/nats` or a socket), one blob (in-process `blob/s3` or a socket) and one document source (`--config-dir` or `--source-appconfig`). It reads its documents through the `config` loader, and its publisher pins in sluis's `publishers` shape ([0027](docs/decisions/0027-the-writers-publisher-pins-file-reuses-sluiss-publishers-block.md)). It refuses a consumer ack wait of 30 s or less ([0026](docs/decisions/0026-the-writers-batch-bound-and-the-ack-wait.md)). `--nats-tls-server-name` is for a broker whose certificate names another host.
- **The lease:** two replicas, one active, through `--lease-store`. The epoch is in the state, in each checkpoint (the extension line `epoch <n>`) and in each seal entry. Failover hardening: a stop-point deadline on every holder write, takeover on the standby's own monotonic clock, and a stale partial bundle skipped by splitting the batch. A stale full bundle stops the log; this is the documented residual ([writer state](docs/reference/writer-state.md), [runbook](docs/runbooks/writer-or-witness-outage.md)).
- **The usage path in the writer** ([0029](docs/decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md), [0030](docs/decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)). The writer splits the envelope and checks every event against `action_meters` ([0028](docs/decisions/0028-the-catalogue-names-the-meters-of-each-action.md)) and the `Meter` documents. It writes the usage log before the audit log, registers both in one state write, holds the events a crash split off, and voids those of a refused message. Redelivery is tested on the spool, NATS JetStream and SQS.
- **`config`:** `AuditCatalogue.action_meters`. A `Meter` document is required only when the `AuditLog` declares a usage log. Action words may hold a hyphen (`url-shortener.link.create`).
- **Packages and images** of both programs in the candidate and release runs, with SBOMs and provenance.

### Changed

- **`seal` (`audit-seal`)** refuses any role on its own uid, root and the overflow uid, and a socket mode open to the world.
- **`emitter`, Go and Rust:** a usage identifier, request id or key is refused if it holds an `@` between two non-empty parts or a pseudonym anywhere in it.

### Planned, decided

- On Kubernetes, `audit-seal` runs as its own pod and the writer reaches it over TLS with a projected ServiceAccount token ([0031](docs/decisions/0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)). It waits for atoom's network listener (B16).


## 0.22.0 - 2026-11-30

One version for the whole repository: every library is tagged 0.22.0, changed or not.

Libraries that changed since v0.21.0:
- `config`
- `emitter`
- `seal`
- `writer`

**Breaking** in the Rust crate `audit-emitter`: `Row` gains `meters` and `Event` gains `usage`, so a struct literal of either must name them (`meters: &[]`, `..Event::default()`). Go only gains fields.

### Added

- **The usage part of the emitters**, Go and Rust ([0006](docs/decisions/0006-the-usage-class.md), [0007](docs/decisions/0007-meters.md), [0017](docs/decisions/0017-the-organisation-of-a-usage-record-is-optional.md), [0021](docs/decisions/0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md), [0022](docs/decisions/0022-the-usage-envelope.md)). One call builds the security record and its usage events under one message id. Each event is a CloudEvents 1.0 event in RFC 8785 form with `customer_id`, `product_id` and an optional `organization_id`. Meters are declared in the table row (`Row.Meters`). Usage rides only on the required call. A message with usage is sent in the versioned envelope (`EncodePayload`, `SplitPayload`), with 1 to 64 events. New shared vectors are in `emitter/vectors/usage-vectors.json`.
- **`seal`**, a new Go module with the binary `audit-seal`: audit's host of atoom's `seal` block, with rules by the caller's uid ([0020](docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md), [0024](docs/decisions/0024-the-seal-host-of-audit-and-who-creates-a-pseudonym-key.md)).
- **`config`**, a new Go module: the configuration kinds `audit.config.v1alpha1` (AuditLog, AuditCatalogue, AuditWitnesses, Meter) and the loader that reads them through atoom's source port and verifies them as signed documents ([0023](docs/decisions/0023-the-fields-of-the-configuration-kinds.md)).
- **`writer`**, a new Go module: the audit writer, moved from sluis behind ports for documents, keys (the seal port), blob and transport ([0020](docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md), [0025](docs/decisions/0025-a-record-with-no-tenant.md)). This release has the library only. The `audit-writer` binary comes in a later release.


## 0.21.0 - 2026-11-26

One version for the whole repository: every library is tagged 0.21.0, changed or not.

Libraries that changed since v0.20.0:
- `emitter`

What is in it:

- atoom 0.9.0: the emitter moves from atoom 0.7.0 to 0.9.0 (the Rust crates `atoom-common`, `atoom-socket` and `atoom-transport`, and the Go modules `github.com/truvity/atoom/common` and `github.com/truvity/atoom/transport`), one copy of atoom in each build. atoom's transport message is now generic ([atoom record 0025](https://github.com/truvity/atoom/blob/v0.9.0/docs/decisions/0025-generic-blob-transport-and-index.md), step B12): `AuditMessage { uid, record, usage }` is `Message { id, payload }`, with field 3 (`usage`) reserved. Both emitters build `Message { id: uid, payload: record }` (Go `transportv1alpha1.Message{Id, Payload}`, Rust `Message { id, payload }`). The field numbers 1 and 2 are kept, so the bytes on the wire, in a spool, a JetStream stream or an SQS queue, are the same: a writer of either release reads them, and records do not change. The payload is the bare record (RFC 8785 JSON, which begins with `{`); the usage part of step 2 goes into the payload in a versioned envelope that a writer tells apart from a bare record by its first byte ([emitters](docs/reference/emitters.md#the-message)).
- [Record 0020](docs/decisions/0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) (accepted; the owner's decisions on the pull request), partly superseding 0008, 0011 and 0015: the writer moves here first, before usage, as a Go service in its own image that reads NATS JetStream through atoom's `transport/nats` and writes S3 through atoom's `blob/s3` (atoom 0.9.0), runs as two replicas with one active by a lease in the store port, fenced by the lease's epoch, takes its signed documents through the source port until atoom's `state` block exists, and seals through audit's own host of the `seal` block; mimic gets its own action table. The plan's steps are reordered: the writer is step 1 and usage step 2. Docs only.

## 0.20.0 - 2026-11-25

One version for the whole repository: every library is tagged 0.20.0, changed or not.

Libraries that changed since v0.19.0:
- `emitter`

What is in it:

- atoom 0.7.0: the emitter moves from atoom 0.5.0 to 0.7.0 (the Rust crates `atoom-common`, `atoom-socket` and `atoom-transport`, and the Go modules `github.com/truvity/atoom/common` and `github.com/truvity/atoom/transport`), one copy of atoom in each build. atoom's transport port and wire are the same, so records do not change, and no code changes: the breaking changes of 0.7.0 are in libraries the emitter does not use (`key/software`, `key/yubikeypiv`, `key/pinrelease`, `key/slotplan`). The correlation header is now `Atoom-Correlation-Id` (a 0.7.x server still reads the old `Sluis-Correlation-Id` after it); the emitter names neither and reads the id through atoom's call context (`call.CorrelationID`, `atoom_socket::call::correlation`), so a product on atoom 0.7.0 gets the id its server read.
- [Record 0019](docs/decisions/0019-floors-are-a-declared-switch.md), partly superseding 0010 and 0006: each log declares `floors: enforce | report` in `AuditLog`, `enforce` when absent, and the configuration check takes no scope, installation or environment name as a switch; "in a production scope" is gone. REQ-AUDIT-058, 059, 060, 136, 137 and 172 are withdrawn and replaced by REQ-AUDIT-196 to 201, with REQ-AUDIT-202 (no `floors` is `enforce`) and REQ-AUDIT-203 (no name is a switch).

## 0.19.0 - 2026-11-24

One version for the whole repository: every library is tagged 0.19.0, changed or not.

Libraries that changed since v0.18.0:
- `emitter`

What is in it:
- atoom 0.5.0: both libraries move from atoom 0.4.0 to 0.5.0 (the Rust crates `atoom-common`, `atoom-socket` and `atoom-transport`, and the Go modules `github.com/truvity/atoom/common` and `github.com/truvity/atoom/transport`). atoom's transport port and wire are the same in both releases, so records do not change. The emitter names no variant of `atoom_socket::ResponseBody`, which atoom 0.5.0 makes opaque, so no code changes. A product on atoom 0.5.0 now gets one copy of atoom in its Rust build, and the emitter's default reader of the correlation id reads that product's call context.

## 0.18.0 - 2026-11-24

One version for the whole repository: every library is tagged 0.18.0, changed or not.

Libraries that changed since v0.17.0:
- `emitter`

What is in it:
- atoom 0.4.0: both libraries move from atoom 0.3.0 to 0.4.0 (the Rust crates `atoom-common`, `atoom-socket` and `atoom-transport`, and the Go modules `github.com/truvity/atoom/common` and `github.com/truvity/atoom/transport`). The transport port is the same in both releases, so records and the wire do not change. A product on atoom 0.4.0 now gets one copy of atoom in its Rust build: with two, the emitter's default reader of the correlation id read the other copy's call context and records lost `metadata.correlation_uid`. A new test emits inside a handler of an `atoom-socket` server and checks that the id the caller sent reaches the record.

## 0.17.0 - 2026-11-22

One version for the whole repository: every library is tagged 0.17.0, changed or not.

First release. Every library is new:
- `emitter`

What is in it:
- The audit emitter, moved from sluis: the Rust crate `audit-emitter` and the Go module `github.com/truvity/audit/emitter`. Both take the product, release, scope and component as configuration, build the pseudonym through a `Mac` the host supplies, and send records over atoom's transport port.
- The pseudonym domain label is the product's configuration, with no default ([record 0018](docs/decisions/0018-the-pseudonym-domain-label-is-the-products.md)).
- The organisation of a usage record is optional ([record 0017](docs/decisions/0017-the-organisation-of-a-usage-record-is-optional.md)).
- The release flow: a candidate check of the source archive on amd64 and arm64, signed tags, an attested and immutable GitHub release.

