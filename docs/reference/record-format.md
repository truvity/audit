# Record format

This page lists the fields of a record and the rules that every record follows.

The decisions are in [0004](../decisions/0004-the-record-format.md) and [0011](../decisions/0011-evidence-encryption-and-pseudonyms.md). This page lists the fields and the rules.

## A security record

A security record is an OCSF event of a core class of the pinned version, written as RFC 8785 canonical JSON. The fields every record has:

| Field | Holds | Set by |
|---|---|---|
| `class_uid`, `activity_id`, `type_uid` | The OCSF class and activity | The action table |
| `metadata.version` | The pinned OCSF version, such as `1.9.0` | The release |
| `metadata.product.name` | The name of the product. It is also the name of the product object. | The release |
| `metadata.product.version` | The product's release, a semantic version | The release |
| `metadata.event_code` | The action, one code per action | The action table |
| `metadata.uid` | The record id, a UUIDv7 in lower-case text form | The emitter |
| `metadata.tenant_uid` | The tenant | The emitter |
| `metadata.log_name` | The scope of the log. The writer refuses a record that names another. | The emitter, checked by the writer |
| `metadata.correlation_uid` | The id that joins the records of one action, such as "asked for" and its later result, so that a reader finds a request without a result: the one the event names, or that of the call being served (1 to 64 of `A-Z`, `a-z`, `0-9`, `_`, `-`; [the correlation id](emitters.md#the-correlation-id)). Where one request causes several such actions, the product uses an id of its own for each | The emitter |
| `metadata.profiles` | Every OCSF profile whose attributes the record uses | The action table |
| `time` | The time of the event, in integer milliseconds | The emitter |
| `status_id`, `status_code` | The outcome and its closed reason | The component |
| `actor.user.uid`, `actor.user.type_id` | The emitting component and its kind (1 user, 2 operator, 3 component, 4 workload or client). For a caller that a gate or a seal host verified: its [canonical workload name](#a-verified-workload-caller), in clear, and type 4 (`Event.VerifiedCaller` in Go, `verified_caller` in Rust). For a gate's refusal before the caller verified: `unknown` and type 0 (`Event.UnverifiedCaller` in Go, `unverified_caller` in Rust; only on class 6003 with the status Failure, and never beside a verified caller; [0042](../decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md)) | The emitter |
| `unmapped.<product>` | The product's own facts, in one closed object | The action table |

- **Pseudonyms.** A person is `p1.<YYYYMM>.<value>`, never a name. See [pseudonyms](#pseudonyms).
- **The project and the log are not fields.** They belong to the log.
- **Lean.** Enum ids carry no captions, except `activity_name` for activity 99 or where the table names one. There are no `observables`, enrichments or `raw_data`. The only `unmapped` key is the product's name.
- **Class attributes.** The attributes that a class requires, and the constants used where nothing is known, are in [0004](../decisions/0004-the-record-format.md#the-attributes-a-class-requires).

## A verified workload caller

A caller that a gate or a seal host verified is the actor of the record ([0038](../decisions/0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md); the owner kept type 4, its question 4).

| Member | Holds |
|---|---|
| `actor.user.uid` | The canonical workload name, `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>`, in clear. It is not a pseudonym and needs no key: it names a ServiceAccount of the platform's catalogue. |
| `actor.user.type_id` | 4, "workload or client". **An extension beyond OCSF 1.9.0's user types** (0, 1, 2, 3 and 99); a tool that checks the type strictly against 1.9.0 will not know it. |
| `unmapped.<product>.issuer` | Optional. The issuer that verified the caller, as the type `ident`. On a gate's refusal it is the token's issuer when that matched an entry of the gate's list, whether or not the caller verified ([0042](../decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md#what-each-reason-carries)). The member's name is the product's to choose (`issuer` is the name of the examples). A new optional member of the table is a minor release of the catalogue ([0004](../decisions/0004-the-record-format.md#one-product-object)). |
| `src_endpoint.name` | Unchanged: the name the transport gave. The type `source` refuses `:`, `/` and `@`, so a canonical name cannot go there. |

**The canonical name is held to its form, strictly,** by the emitters before they send and by the writer before it stores: the scheme `spiffe://`; a trust domain of dot-separated DNS labels; then exactly the four pairs `k8s/<cluster>/ns/<namespace>/sa/<sa>`, in that order; the cluster and the namespace one DNS label each, the ServiceAccount one or more dot-separated DNS labels; a DNS label is 1 to 63 of `a-z`, `0-9` and `-`, beginning and ending with a letter or a digit; at most 256 bytes in all. A port, a user, a query, a fragment, a wildcard, an upper-case letter, an empty segment and a trailing slash are refused. A pseudonym (`p1.`...), an e-mail address and a component name are not canonical names, so a pseudonymised type 4 uid is refused. The emitters refuse with the reason `schema` and the path `actor.user.uid`; the writer refuses the record with the same reason and path. The shared vectors (`emitter/vectors/record-vectors.json`: `workload_names`, the verified-caller cases and refusals) run through both emitters and the writer.

**The pseudonym rule stays** for a person and for a workload or a client that is the *subject* of a record: the `user` object of an Authentication record or `resources[].uid` of an API Activity record, with type 3 ([0011](../decisions/0011-evidence-encryption-and-pseudonyms.md#pseudonyms)).

**The writer's rule about the actor.** For type 3 the actor is still the emitter that the transport saw, so one component cannot write as another. For type 4 the actor is the verified caller and not the emitter, so the rule becomes a list: the writer takes a type 4 actor **only from an emitter that its operator listed**, with `--workload-emitters` (comma separated, each `<component>@<scope>` with the writer's own scope). The default list is **empty**, which refuses every type 4 record with the reason `emitter` and the path `actor.user.uid`; so does an emitter that is not on it, the workload itself and a component of another scope included. For a listed emitter the uid is held to the canonical form, as above, and is not compared with the emitter. Record 0039 ([#79](https://github.com/truvity/audit/pull/79)) decides who the emitter is: the gate's own emitter, one gate project for each scope, shared by every gate in that scope. So the list of a gate project's writer holds the one emitter name of its scope's gates, and the writer of any other project lists none. The flag is the writer's start-up setting, like `--usage-socket`; the writer has no per-emitter permission in its documents.

**A gate's refusal before the caller verified** names no caller: its actor is `unknown` with type 0 ([0042](../decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md), which lists the nine closed reasons of a gate refusal and the members each carries). Its closed reason is in `status_code`. The writer takes this actor **only when all of these hold**: the emitter that the transport saw is on `--workload-emitters`; `actor.user.uid` is exactly `unknown` and `actor.user.type_id` is the integer 0; `class_uid` is 6003 API Activity; and `status_id` is 2, Failure. Any other record whose actor is `unknown`, from an emitter that is not listed, on another class, with another status or of another type, is refused with the reason `emitter` and the path `actor.user.uid`, as a uid that is not the emitter always was; `unknown` with type 4 is refused as a name that is not canonical. A refusal after the caller verified names it with type 4, as an accepted record does ([0042](../decisions/0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md)): a type 4 actor from a listed emitter is taken on a success and on a failure alike. The emitters write this actor when the event sets `UnverifiedCaller` (Go) or `unverified_caller` (Rust), and never on their own; they refuse it, with the reason `schema` and the path `actor.user.uid`, beside a verified caller, on a class other than 6003, and with any status but Failure. The shared vectors hold the record and the refusals, and the writer takes the record the emitters build.

## The emitter's fields

The emitter adds `lost` to the product object of any record: `{"process": <16 hex digits>, "total": <integer>, "since": <ms>}`. It carries the running total of best-effort facts that one process failed to deliver for the record's tenant ([0005](../decisions/0005-the-security-class.md)). The writer refuses it in an event from a caller. The writer and the emitters check the member and then hold the rest of the product object to the action's schema, so no catalogue need declare it; any other value is refused with the reason `schema` at `unmapped.<product>.lost` or the member of it. A schema that does declare it keeps working, also one that requires it. A reader takes the highest `total` per component, tenant and process, and never sums.

The emitter adds `caller_lost` to the product object of an event that carries a caller's count (record 0052): `{"process": <16 hex digits>, "total": <integer>, "since": <ms>}`, the best-effort facts of the record's tenant that the caller lost before a call or without an answer, beside `lost`, which counts what the emitter itself failed to deliver. The writer and the emitters check the member and then hold the rest of the product object to the action's schema, so no catalogue declares it. Any other value is refused with the reason `schema` and the path `unmapped.<product>.caller_lost`. A reader treats its totals as it treats those of `lost`.

The emitter adds `original_id` to the product object of a repair: the message id of the row that was refused as too old, or whose content a person had to correct, as a canonical UUIDv7 made before `metadata.uid` ([0050](../decisions/0050-when-a-product-may-use-an-outbox.md), [emitters](emitters.md#a-repair-names-the-message-it-stands-for)). The writer and the emitters check the member and then hold the rest of the product object to the action's schema. So no catalogue declares it, and a catalogue made before the member takes it. A value of another form is refused with the reason `schema` and the path `unmapped.<product>.original_id`.

## Canonical form and bounds

| Rule | Value |
|---|---|
| Serialisation | RFC 8785 (JSON Canonicalization Scheme). The same bytes travel end to end. |
| Strings | UTF-8, never normalised by the writer |
| Integers | Within plus or minus (2^53 - 1). A value that can exceed the bound is a string. |
| Floating point | Never. The emitter and the writer refuse a number that is not an integer. |
| Times | Integer milliseconds |
| Duplicate keys | Refused |
| Free text | Bounded. The value types of [the action table](action-table-and-catalogue.md#value-types) give each field its bound. |
| Record size | At most 16 KiB. The largest real record is about half of it. |
| Check | The writer parses the record, canonicalises it again and refuses it if the bytes differ. It then stores the bytes it received. A verifier hashes the stored bytes and never re-serialises. |
| Hash | SHA-384 over the canonical bytes. The record's own hash is kept inside the sealed part of its entry. |

What a record never carries: a secret, an e-mail address, a name, a phone number, a token, an IP address, a path, a query, a header or a parameter value.

## The entry in a log

A log entry is an envelope in clear plus the sealed record.

| Part | Holds |
|---|---|
| Envelope | The id (`metadata.uid`), the time, the tenant (`metadata.tenant_uid`, absent when the record names none, [0025](../decisions/0025-a-record-with-no-tenant.md)), `class_uid`, `activity_id`, `status_id`, `actor.user.type_id`, and the writer's stamps: the time it recorded the entry and its own instance |
| Sealed record | The canonical record, sealed under the tenant's `evidence` key (the scope's own key, seal scope `""`, when it names none), bound to the address `[scope, tenant or "-", "audit-entry", "<project>/audit/<log>/<record id>"]` |

The envelope leaves out `metadata.event_code`. Apart from the stamps, it is a projection of the record that the writer computes before sealing. A component that opens an entry checks that the two agree. A usage entry, in the usage log, has the same form: the event's `id`, the record's `metadata.uid` and `metadata.tenant_uid`, the time of use, the event `type` in clear, the writer's stamps, and the event sealed at `[scope, tenant or "-", "audit-entry", "<project>/usage/<log>/<uid>/<n>"]` ([usage event](usage-event.md#the-entry-in-the-usage-log), [0029](../decisions/0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md)).

The leaf of the tree is the hash of the whole entry, ciphertext included. [The bytes of an entry](#the-bytes-of-an-entry) says exactly which bytes these are.

A **seal entry** ends each batch of each log; the usage log's counts its usage entries as `records`, lists in `void` the held usage events of a refused message ([0030](../decisions/0030-a-held-usage-event-whose-message-is-refused-is-voided.md)), and the refusals are counted in the audit log's alone. It is in clear and is not a tenant's record: the record count, the count of refused messages, and for each reason how many (`refused_by`), the writer instance, the observed clock offset, and `time_checks`: `{"run": true}`, or `{"run": false, "why": "unobserved" | "unsynchronised" | "stepped"}`. A writer under a lease also names the epoch of its lease in `writer.epoch` ([writer state](writer-state.md#the-lease-and-its-epoch)).

## The bytes of an entry

An entry is one JSON object as RFC 8785 canonical JSON: UTF-8, the members sorted, no white space and no line end. It is at most 65,535 octets. In its bundle it stands after its length, two octets, big-endian ([`tlog-tiles`](https://c2sp.org/tlog-tiles)). Its leaf hash is SHA-256 over the octet `0x00` and the entry, as RFC 9162 has it for a tree of SHA-256.

The member `entry` names the kind. Every time is in milliseconds and every number is an integer.

| Member | `record` | `usage` | `seal` |
|---|---|---|---|
| `time` | the record's time | the record's time, which is the time of use | |
| `metadata.uid` | the record's id | the record's id | |
| `metadata.tenant_uid` | the tenant; absent when the record names none | the same | |
| `class_uid`, `activity_id`, `status_id`, `actor.user.type_id` | the record's | | |
| `id` | | the event's id, `<uid>/<n>` | |
| `type` | | the meter | |
| `sealed` | the sealed record | the sealed event | |
| `writer.instance`, `writer.recorded_at` | the writer's stamps | the same | the same |
| `writer.epoch` | | | the epoch of the lease; absent without a lease |
| `records`, `duplicates`, `refused` | | | the counts of the batch |
| `refused_by` | | | a list of `{"count": n, "reason": word}`, sorted by the reason; absent when the batch refused nothing |
| `clock` | | | `{"observed": false}`, or `{"observed": true, "offset_us": n, "synced": true or false}` |
| `time_checks` | | | `{"run": true}`, or `{"run": false, "why": word}` |
| `void` | | | a list of event ids, sorted; in the usage log only, and absent when the batch voided nothing |

An empty cell means that the kind never has the member. A reader refuses an entry of a kind it does not know, and does not skip it in silence.

**`sealed`** is standard base64 with padding (RFC 4648, section 4) of an envelope of [atoom's `seal` block](https://atoom.id/blocks/seal):

| Octets | Holds |
|---|---|
| 1 | The version of the envelope, `0x01` |
| 1 | The code of the purpose. `evidence` is `0x02`. |
| 4 | The generation of the data key, big-endian |
| 12 | The nonce |
| the rest, less 16 | The ciphertext: AES-256-GCM under the data key |
| 16 | The tag |

The authenticated data is `atoom-seal-v1`, then the first 6 octets of the envelope, then each part of the address after its length in 2 octets, big-endian. The parts of the address are those of [the table above](#the-entry-in-a-log). The plaintext is the canonical record, or the usage event as its message carried it.

**Examples.** [`entry-vectors.json`](../../writer/internal/writerd/testdata/entry-vectors.json) holds an example of every kind, with the data key, the address and the plaintext of the sealed ones, and the leaf hash. A test holds the writer to them, and opens each one as this page says, without atoom's code. An example that is published does not change: a log that exists keeps its bytes. A new form of an entry needs a decision record.

## Pseudonyms

`p1.<epoch>.<value>`:

- `<epoch>` is the UTC month as `YYYYMM`.
- `<value>` is the first 128 bits, in base64url without padding, of `Mac` with HMAC-SHA384 under the tenant's `pseudonym` key of that epoch.
- The input is the scope, the tenant, the kind of identity and its stable identifier, each part prefixed with its length as a 4-byte big-endian integer. The domain-separation label is bound in by the host of the key.
- A caller may make the pseudonym itself, under a key of its own, and the emitter writes it as it is ([a ready pseudonym](emitters.md#a-ready-pseudonym), [0054](../decisions/0054-a-caller-may-replace-a-persons-identifier-itself.md)). The record does not say which way made it.
- `unknown` is not a pseudonym. A record that established no person says `uid` `unknown` and `type_id` 0.

## Identifiers

| Id | Form |
|---|---|
| Record id, `metadata.uid` | UUIDv7 (RFC 9562), lower-case text. Set once by the emitter for the whole message. |
| Usage event id | `<metadata.uid>/<n>`, `n` from 0 |
| Process id in `lost` | 16 lower-case hex digits, random for the life of one emitter |
| Quarantined object | `quarantine/<sha384 of the message, lower-case hex>` |
| Part of a quarantined message over 1 MiB | `quarantine/parts/<sha384 of the message>/<n>`, `n` from 0; sealed at the message's address id followed by `/<n>` |

## Versions

A log holds records of several releases and several OCSF versions. Readers handle each by the version it names. Within a major version of a product, a field of its object is only added, never removed or retyped.
