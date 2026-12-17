# 0039. The receiving gate records the verified caller

Status: accepted, 2026-12-15 (the decisions on the pull request: the gate owners' answers, agreed by the owner). A design record with no build yet. The owners of the gate answered its five questions on the pull request on 2026-12-15, each as recommended, in [The gate owners' choices](#the-gate-owners-choices), and the owner agreed. It follows [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) and amends no record. Partly superseded by [0042](0042-a-gate-refusal-has-nine-closed-reasons-and-names-a-caller-that-verified.md): a refusal after the caller verified names it (type 4), the closed reasons are nine (a caller not allowed at this door or for this tenant, the gate could not check, policy denied), and of the gate's refusals that are not about the token only a denial by policy is recorded.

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

The maintainer's direction fixes what the gate records. The owners of the gate answered the five questions on 2026-12-15, and [What the gate owners' answers fix](#what-the-gate-owners-answers-fix) says how. The options they chose from are kept in [The gate owners' choices](#the-gate-owners-choices).

- **The gate that accepts a workload token records the verified caller.** The record is made where the token is checked, from what the check established.
- **What the record holds.**
  - The verified canonical name in `actor.user.uid`, in clear, with `actor.user.type_id` 4 ([0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md#how-a-record-names-a-verified-caller)). A workload name is not personal data.
  - The issuer in an optional member of the product object, `unmapped.<product>`.
  - The audience of the token, in a second optional member. It is the receiver's own.
  - The token id (`jti`) in a third, where the issuer gives one. It names the token and is not the token. Session's record carries a `jti` the same way.
  - `src_endpoint.name` is the transport's name, as everywhere. A canonical name cannot go there, because its type refuses `:`, `/` and `@` ([action table and catalogue](../reference/action-table-and-catalogue.md)).
- **The optional members are one minor release** of the product's catalogue ([0004](0004-the-record-format.md#one-product-object)): the issuer, the audience and the `jti`, and for the window of question 3 a count and the first and last time. Their names are the product's to choose.
- **What a record never holds:** the token, the header, a claim the gate did not verify, or text a caller wrote ([0004](0004-the-record-format.md#canonical-json-and-bounds)).
- **A refusal names no verified caller.** A token that did not verify has no canonical name, so a refusal says `unknown` with type 0, as [0004](0004-the-record-format.md#the-attributes-a-class-requires) says for a record that established no subject. It carries a closed reason (the list is below). It names the issuer only when the token's issuer matched an entry of the configured list.
- **The emitter's mode follows 0005.** A refusal is best effort, and so is an accepted record (below).

The records that fix the fields are linked at the top: [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) for the caller's name and the issuer, [0002](0002-pieces-and-holders.md) for the transport's identity line, [0004](0004-the-record-format.md) for the format, and [0013](0013-access.md) for the token-source declaration that lists the issuers.

### What the gate owners' answers fix

- **The class is 6003 API Activity** ([question 1](#1-the-event-class)). The event is a call arriving at an API, allowed or refused. The verified name stays in clear in the actor.
- **The emitter is one gate project for each scope, shared by every gate in that scope** ([question 2](#2-which-emitter-writes-it)). The audited product never holds or shapes the record, and the cost is one writer for each scope, not one for each gate.
- **One record for each (caller, issuer, audience) in a window, plus every refusal** ([question 3](#3-the-volume)).
  - The window is 300 seconds, the shortest per-issuer lifetime cap of [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md). A token that outlives one window is seen again in the next.
  - The record of a window carries a count and the first and last time, in optional members, and at most one `jti`.
  - The gate flushes the open window on a graceful shutdown, so a crash loses at most the open window, and that loss is counted ([0005](0005-the-security-class.md)).
  - Accepted records are best effort and never on the call's path. A required emit is not offered.
- **Every refusal is recorded** ([question 4](#4-refusals)), best effort, with the loss counted ([0005](0005-the-security-class.md)). A refusal is never merged into a window.
  - The closed reasons a gate gives are: no token, a malformed token, an issuer not on the list, a signature that does not verify, a token outside its lifetime (expired, not yet valid, or longer than the issuer's cap), a wrong audience, and a caller not on the list.
  - A network wall in front of the gate is what bounds a flood. If a flood still threatens the log, the fallback is option B, a cap for each source with the dropped counted, never C (sampling).
- **The records go to the security log of the gate's project** ([question 5](#5-the-retention-class)), with a retention no shorter than the longest retention of the logs the gated services write. The number is declared for each scope by its owners, in `AuditLog`, for that scope's compliance profile. It has no default, and a locked retention is never shortened ([0010](0010-lock-modes-retention-and-compliance-floors.md)).

## Built and planned

Nothing of this record is built. It waits on [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) and on atoom's shared token verifier. The requirement rows are written when the record is accepted.

## The gate owners' choices

Each question has options, their pros and cons, and the recommendation that was made. The owners of the gate answered all five on the pull request on 2026-12-15, each as recommended. The chosen option is in bold, and the others stay as considered.

### 1. The event class

| Option | Pros | Cons |
|---|---|---|
| **A. 6003 API Activity** | The event is a call arriving at an API and being allowed or refused. The class has `actor`, `src_endpoint` and `api.operation`, which a call needs. It requires no `user` object, so no pseudonym is asked for a workload that is recorded in clear. The refusal is `status_id` with a closed reason | A reader that looks for sign-ins in 3002 does not see these |
| B. 3002 Authentication | The token check is an authentication, and security tools look there | The class requires `user`, whose `uid` is a pseudonym in [0004](0004-the-record-format.md#the-attributes-a-class-requires), so a name in clear fits it badly. The caller would be both actor and user |
| C. The accepted-bearer action of session (3002, activity 99) | The same shape as session, so one reader query serves both | Same cons as B, and it ties the gate's catalogue to session's product object |

Decided: **A** (the gate owners' choice, 2026-12-15), as recommended. The event is a call arriving at an API, allowed or refused. The fit is the call, not a sign-in, and it keeps the verified name in clear in the actor, the field made for it.

### 2. Which emitter writes it

| Option | Pros | Cons |
|---|---|---|
| A. The gate's own emitter, with a project of its own for each gate | The audited product cannot write, change or hold back the record. The gate needs no `Mac` right, since it records no pseudonym | A writer, a queue and a seal host for each gate ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md) shows the cost) |
| B. The product's emitter | No new project. The records sit beside the product's other records | The gate must hand the verified name to the product, and the product must trust that. A compromised product can omit or change it. [0002](0002-pieces-and-holders.md) lets only the project's emitters publish to its queue |
| **C. The gate's own emitter, with one gate project for each scope, shared by every gate in it** | Independent of the product, and one writer for all gates of the scope | The gates of different products share a log, so they share one retention (question 5). A gate that is down for one product shares the project's writer |

Decided: **C** (the gate owners' choice, 2026-12-15), as recommended. The audited product never holds or shapes the record, and the cost is one writer for each scope, not one for each gate.

### 3. The volume

| Option | Pros | Cons |
|---|---|---|
| A. One record for each call | Exact. The record of each token is its own | The rate of the calls becomes the rate of the log. A busy path costs as much as a usage log. A required emit would put the log on the call's path |
| B. Sampled | Bounded | A rare caller is lost, and a log that samples cannot answer "did this workload ever call this service" |
| **C. One record for each caller and audience in a time window, plus every refusal** | Volume follows the number of callers and not the number of calls. Each pair is seen. It stands where an issuer's mint record would have stood. A refusal is never merged away | A record is made when the window closes, so a crash loses the open window (counted as loss, [0005](0005-the-security-class.md)). It carries a count and the first and last time in more optional members, and at most one `jti` |

Decided: **C** (the gate owners' choice, 2026-12-15), as recommended, keyed by (caller, issuer, audience). It records who called whom and when at a bounded cost, and every refusal stays whole. The window is 300 seconds, the shortest per-issuer lifetime cap of [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md), so a token that outlives one window is seen again in the next. The gate flushes the open window on a graceful shutdown, so a crash loses at most the open window, and that loss is counted ([0005](0005-the-security-class.md)). Accepted records are best effort and never on the call's path; a required emit is not offered.

### 4. Refusals

| Option | Pros | Cons |
|---|---|---|
| **A. Every refusal is recorded** | As [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event) says: a refusal is audited. A probing caller is seen | A flood of bad tokens is a flood of records |
| B. Each refusal is recorded, and a flood from one source is capped, with the dropped counted | The log is bounded | The cap is a rule to choose and to test |
| C. Refusals are sampled | Bounded | An attack can hide in the sample |

Decided: **A** (the gate owners' choice, 2026-12-15), as recommended. Refusals are recorded each time, as best effort with the loss counted ([0005](0005-the-security-class.md)), each with one of the closed reasons in [What the gate owners' answers fix](#what-the-gate-owners-answers-fix). A network wall in front of the gate is what bounds a flood. If a flood still threatens the log, B (a cap for each source, with the dropped counted) is the fallback, never C.

### 5. The retention class

| Option | Pros | Cons |
|---|---|---|
| **A. The security log of the gate's project, with a retention the owners declare** | Evidence of who called a service is kept like the other security records. One log, one lock ([0010](0010-lock-modes-retention-and-compliance-floors.md)) | A retention is never shortened once locked, so the number must be right. It has no default |
| B. A shorter retention than the logs the calls protect | Less to keep | A caller's record can expire before the record of what it did |
| C. The usage log | Billing-style retention | The record is not usage. It would pass through meters it has none of |

Decided: **A** (the gate owners' choice, 2026-12-15), as recommended: the security log of the gate's project, with a retention no shorter than the longest retention of the logs the gated services write. The number is declared for each scope by its owners, in `AuditLog`, for that scope's compliance profile.

## Consequences

- With no token service of ours, the log still says who called what. The record is made by the party that checked.
- A record in clear names a workload. It holds no personal data, so the crypto-shredding of [0011](0011-evidence-encryption-and-pseudonyms.md) does not touch it.
- The product's catalogue gains optional members: the issuer, the audience and the `jti`, and for the window a count and the first and last time.
- The gates of every product in a scope share one gate project, so they share one writer and one retention, and the retention follows the longest-kept of the logs they guard.
- A crash loses at most one open window of accepted records, and a flood of refusals can lose refusals; both losses are counted, never silent.
- The gate's owners write a catalogue before the gate emits, and a writer that reads an older one quarantines the record until then ([0004](0004-the-record-format.md#the-action-table-the-catalogue-and-validation)).

## Roads not taken

- **No record, only a metric at the gate.** A metric says how many, and not who. It is not evidence, and the log's seal does not cover it. Session counts accepted bearers this way when its opt-in is off.
- **A record of the issuance by a token service of ours.** The platform runs none, and the clouds issue the tokens.
- **The product records the caller from a header the gate sets.** The product would trust a header, and [0004](0004-the-record-format.md#canonical-json-and-bounds) refuses text a caller wrote. A role or an identity comes from a verified token only ([0031](0031-on-kubernetes-the-writer-reaches-audit-seal-over-tls-with-a-projected-token.md)).
- **The canonical name in `src_endpoint.name`.** It would change the shape of the class, which is a new major version ([0004](0004-the-record-format.md#the-attributes-a-class-requires)). [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md) records this road too.
