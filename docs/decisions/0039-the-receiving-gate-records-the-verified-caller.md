# 0039. The receiving gate records the verified caller

Status: proposed, 2026-12-15 (the maintainer's direction of 2026-12-15; a design record with no build yet; five questions are open and are to be settled with the owners of the gate, so this record decides none of them). It follows [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) and amends no record.

## Context

- **Calls between services carry a workload token.** A gate beside the receiving service verifies it ([0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md)). The token is issued by the cloud that runs the caller. No token service of ours runs.
- **So there is no issuance to record.** An issuer of our own would write one record when it mints a token. A cloud's issuer writes nothing to this log. The only place that knows who called, and with which token, is the gate that accepts it.
- **The same shape exists in session.** For an issuer whose mints the installation's audit does not hold, session offers an opt-in that writes one record for each accepted bearer ([session record 0040](https://github.com/truvity/session/blob/master/docs/decisions/0040-bearer-callers-beside-browsers.md)). The record carries the subject, the issuer, the route, the client and the `jti`, and never the token. Session counts the same event as a metric when the opt-in is off.
- **What the log already says.**
  - [0004](0004-the-record-format.md): every call is audited, a refusal included. A record never carries a token, and never text a caller wrote. `src_endpoint.name` is the name the transport gave.
  - [0005](0005-the-security-class.md): the fact of a refusal is best effort, and its loss is counted.
  - [0002](0002-pieces-and-holders.md): each project has its own queue, and only the project's emitters publish to it.
- **A gate knows no tenant.** It knows a workload and an audience. [0025](0025-a-record-with-no-tenant.md) lets a record name none.

## Decision

This is what the maintainer's direction fixes. Everything else is in "Open".

- **The gate that accepts a workload token records the verified caller.** The record is made where the token is checked, from what the check established.
- **What the record holds.**
  - The verified canonical name in `actor.user.uid`, in clear, with `actor.user.type_id` 4 ([0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md#how-a-record-names-a-verified-caller)). A workload name is not personal data.
  - The issuer in an optional member of the product object, `unmapped.<product>`.
  - The audience of the token, in a second optional member. It is the receiver's own.
  - The token id (`jti`) in a third, where the issuer gives one. It names the token and is not the token. Session's record carries a `jti` the same way.
  - `src_endpoint.name` is the transport's name, as everywhere. A canonical name cannot go there, because its type refuses `:`, `/` and `@` ([action table and catalogue](../reference/action-table-and-catalogue.md)).
- **Three optional members are one minor release** of the product's catalogue ([0004](0004-the-record-format.md#one-product-object)). Their names are the product's to choose.
- **What a record never holds:** the token, the header, a claim the gate did not verify, or text a caller wrote ([0004](0004-the-record-format.md#canonical-json-and-bounds)).
- **A refusal names no verified caller.** A token that did not verify has no canonical name, so a refusal says `unknown` with type 0, as [0004](0004-the-record-format.md#the-attributes-a-class-requires) says for a record that established no subject. It carries a closed reason. It names the issuer only when the token's issuer matched an entry of the configured list.
- **The emitter's mode follows 0005.** A refusal is best effort. Whether an accepted record may be required is part of question 3.

The records that fix the fields are linked at the top: [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) for the caller's name and the issuer, [0002](0002-pieces-and-holders.md) for the transport's identity line, [0004](0004-the-record-format.md) for the format, and [0013](0013-access.md) for the token-source declaration that lists the issuers.

## Built and planned

Nothing of this record is built. It waits on [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md), on atoom's shared token verifier, and on the answers below. The requirement rows are written when the record is accepted.

## Open

Each question has options and a recommendation. The owners of the gate settle them with the maintainer.

### 1. The event class

| Option | Pros | Cons |
|---|---|---|
| A. 6003 API Activity | The event is a call arriving at an API and being allowed or refused. The class has `actor`, `src_endpoint` and `api.operation`, which a call needs. It requires no `user` object, so no pseudonym is asked for a workload that is recorded in clear. The refusal is `status_id` with a closed reason | A reader that looks for sign-ins in 3002 does not see these |
| B. 3002 Authentication | The token check is an authentication, and security tools look there | The class requires `user`, whose `uid` is a pseudonym in [0004](0004-the-record-format.md#the-attributes-a-class-requires), so a name in clear fits it badly. The caller would be both actor and user |
| C. The accepted-bearer action of session (3002, activity 99) | The same shape as session, so one reader query serves both | Same cons as B, and it ties the gate's catalogue to session's product object |

**Recommendation: A.** The fit is the call, not a sign-in, and it keeps the name in clear in the field made for an actor.

### 2. Which emitter writes it

| Option | Pros | Cons |
|---|---|---|
| A. The gate's own emitter, with a project of its own for each gate | The audited product cannot write, change or hold back the record. The gate needs no `Mac` right, since it records no pseudonym | A writer, a queue and a seal host for each gate ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) shows the cost) |
| B. The product's emitter | No new project. The records sit beside the product's other records | The gate must hand the verified name to the product, and the product must trust that. A compromised product can omit or change it. [0002](0002-pieces-and-holders.md) lets only the project's emitters publish to its queue |
| C. The gate's own emitter, with one gate project for each scope, shared by every gate in it | Independent of the product, and one writer for all gates of the scope | The gates of different products share a log, so they share one retention (question 5). A gate that is down for one product shares the project's writer |

**Recommendation: C.** It keeps the record out of the audited product's hands without a writer for each gate.

### 3. The volume

| Option | Pros | Cons |
|---|---|---|
| A. One record for each call | Exact. The record of each token is its own | The rate of the calls becomes the rate of the log. A busy path costs as much as a usage log. A required emit would put the log on the call's path |
| B. Sampled | Bounded | A rare caller is lost, and a log that samples cannot answer "did this workload ever call this service" |
| C. One record for each caller and audience in a time window, plus every refusal | Volume follows the number of callers and not the number of calls. Each pair is seen. It stands where an issuer's mint record would have stood. A refusal is never merged away | A record is made when the window closes, so a crash loses the open window (counted as loss, [0005](0005-the-security-class.md)). It carries a count and the first and last time in more optional members, and at most one `jti` |

**Recommendation: C.** It records who called whom and when at a bounded cost, and every refusal stays whole. The length of the window is Open to the gate's owners.

### 4. Refusals

| Option | Pros | Cons |
|---|---|---|
| A. Every refusal is recorded | As [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event) says: a refusal is audited. A probing caller is seen | A flood of bad tokens is a flood of records |
| B. Each refusal is recorded, and a flood from one source is capped, with the dropped counted | The log is bounded | The cap is a rule to choose and to test |
| C. Refusals are sampled | Bounded | An attack can hide in the sample |

**Recommendation: A.** Refusals are recorded each time, as best effort with the loss counted ([0005](0005-the-security-class.md)). A network wall in front of the gate is what bounds a flood. If a flood still threatens the log, choose B then, and not C.

### 5. The retention class

| Option | Pros | Cons |
|---|---|---|
| A. The security log of the gate's project, with a retention the owners declare | Evidence of who called a service is kept like the other security records. One log, one lock ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | A retention is never shortened once locked, so the number must be right. It has no default |
| B. A shorter retention than the logs the calls protect | Less to keep | A caller's record can expire before the record of what it did |
| C. The usage log | Billing-style retention | The record is not usage. It would pass through meters it has none of |

**Recommendation: A**, with a retention no shorter than the longest of the logs that the gated services write. The number is the owners' to declare, in `AuditLog`, for the compliance profile of the scope.

## Consequences

- With no token service of ours, the log still says who called what. The record is made by the party that checked.
- A record in clear names a workload. It holds no personal data, so the crypto-shredding of [0011](0011-evidence-encryption-and-pseudonyms.md) does not touch it.
- The product's catalogue gains optional members, at least the issuer, the audience and the `jti`, and with the window of question 3 a count and two times.
- Whichever way the questions are settled, the gate's owners write a catalogue before the gate emits, and a writer that reads an older one quarantines the record until then ([0004](0004-the-record-format.md#the-action-table-the-catalogue-and-validation)).

## Roads not taken

- **No record, only a metric at the gate.** A metric says how many, and not who. It is not evidence, and the log's seal does not cover it. Session counts accepted bearers this way when its opt-in is off.
- **A record of the issuance by a token service of ours.** The platform runs none, and the clouds issue the tokens.
- **The product records the caller from a header the gate sets.** The product would trust a header, and [0004](0004-the-record-format.md#canonical-json-and-bounds) refuses text a caller wrote. A role or an identity comes from a verified token only ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)).
- **The canonical name in `src_endpoint.name`.** It would change the shape of the class, which is a new major version ([0004](0004-the-record-format.md#the-attributes-a-class-requires)). [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) records this road too.
