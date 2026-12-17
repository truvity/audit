# 0042. A gate refusal has nine closed reasons, and names a caller that verified

Status: accepted, 2026-12-17 (the gate owners' decisions, 2026-12-17). A design record with no build yet. Partly supersedes [0039](0039-the-receiving-gate-records-the-verified-caller.md): the rule that a refusal names no verified caller, the closed list of a gate's refusal reasons, and which refusals "every refusal" covers. [What this does to the words of 0039](#what-this-does-to-the-words-of-0039) lists the words it overtakes. Everything else in 0039 stands.

## Context

- **0039 fixes what a receiving gate records.** It records the verified caller of an accepted call, and every refusal, best effort ([0039](0039-the-receiving-gate-records-the-verified-caller.md)). A refusal carries one of seven closed reasons. It says `unknown` with type 0, because "a token that did not verify has no canonical name".
- **The gate's owners mapped the gate's refusal words onto those seven reasons.** Three kinds of refusal did not fit.
  - **The gate could not check.** The issuer is on the gate's list, but the gate holds no recent key set for it. This is the gate's own unavailability, not the caller's fault. A seal host answers the same case with `unavailable` and the reason `keys` ([0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md#2-the-key-sets-cache-and-refresh-bounds)).
  - **A refusal after the token verified.** The token is good, but the caller is not allowed at this door, or for this tenant. The gate knows the caller's canonical name. 0039's rule would still record `unknown`.
  - **Refusals that are not about identity.** The gate also refuses when the policy it consults denies the call, when the policy service is unavailable, on a rate limit, when it is not ready, on a body too large, and on an upstream failure.
- **What the log already says.**
  - [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event): every call is audited, a refusal included. A record that established no subject says `unknown` with type 0 ([0004](0004-the-record-format.md#the-attributes-a-class-requires)).
  - [0005](0005-the-security-class.md): the fact of a refusal is best effort, and its loss is counted.
  - [0038](0038-a-seal-host-accepts-workload-tokens-from-a-configured-list-of-issuers.md#how-a-record-names-a-verified-caller): a verified caller is named by its canonical name, in clear, with type 4.
- **The product never sees a call that the gate refused.** The gate's record is the only audit record of that refusal.

## Decision

The gate's owners answered the three questions on 2026-12-17, in [The gate owners' choices](#the-gate-owners-choices).

- **"The gate could not check" is a closed reason of its own** ([question 1](#1-the-gate-could-not-check)). It names the issuer, because the issuer matched the list. It carries no `jti`, because nothing verified.
- **A refusal after the caller verified names the verified caller** ([question 2](#2-a-refusal-after-the-caller-verified)). The record names it as an accepted record does: the canonical name in `actor.user.uid` with `actor.user.type_id` 4, the issuer, and the `jti` and the audience where present.
  - **0039's `unknown` with type 0 stays for every refusal before the caller verified.**
  - **0039's reason "a caller not on the list" widens** to "a caller not allowed at this door or for this tenant". It covers both a subject that is not on the issuer's list and a verified caller that is not allowed for the route or the tenant.
- **A refusal by policy is recorded, with the closed reason "policy denied"** ([question 3](#3-a-refusal-by-policy-and-the-gates-other-refusals)). It names the verified caller, as above.
- **The gate's other refusals are not audit records.** The policy service unavailable, a rate limit, not ready, a body too large and an upstream failure stay in the gate's operational log. They say nothing about who the caller is or what it may do.
- **Every recorded refusal is best effort, with its loss counted** ([0005](0005-the-security-class.md)), and is never merged into a window, as 0039 says.

### The closed reasons of a gate refusal

A refusal that the gate records carries exactly one of these nine reasons:

1. **No token.** The call carries none.
2. **A malformed token.** The token cannot be read as a token.
3. **An issuer not on the list.** The token's issuer matches no entry of the gate's list.
4. **A signature that does not verify.** The issuer matched, and the signature fails against its key set.
5. **A token outside its lifetime.** Expired, not yet valid, or longer than the issuer's cap.
6. **A wrong audience.** The token's audience is not the receiver's own.
7. **A caller not allowed at this door or for this tenant.** A subject that is not on the issuer's list, or a verified caller that is not allowed for the route or the tenant.
8. **The gate could not check.** The issuer is on the list, and the gate holds no recent key set for it.
9. **Policy denied.** The policy the gate consults denied the call of a verified caller.

**The reason words are the product's own.** Each is a `status_code` word of the gate's product, of the type `reason` ([action table and catalogue](../reference/action-table-and-catalogue.md#value-types)). This record fixes the meanings, not the strings.

### What each reason carries

| Reason | Actor | Issuer | `jti` | Audience |
|---|---|---|---|---|
| 1. No token | `unknown`, type 0 | No | No | No |
| 2. A malformed token | `unknown`, type 0 | No | No | No |
| 3. An issuer not on the list | `unknown`, type 0 | No | No | No |
| 4. A signature that does not verify | `unknown`, type 0 | Yes | No | No |
| 5. A token outside its lifetime | `unknown`, type 0 | Yes | Yes, where present | No |
| 6. A wrong audience | `unknown`, type 0 | Yes | Yes, where present | No |
| 7. A subject not on the issuer's list | `unknown`, type 0 | Yes | Yes, where present | Yes |
| 7. A listed caller not allowed here | The canonical name, type 4 | Yes | Yes, where present | Yes |
| 8. The gate could not check | `unknown`, type 0 | Yes | No | No |
| 9. Policy denied | The canonical name, type 4 | Yes | Yes, where present | Yes |

- **The issuer only on 4 to 9.** On those the token's issuer matched an entry of the list. On 1 to 3 there is no issuer that matched.
- **The `jti` only on 5, 6, 7 and 9.** On those the signature verified, so the `jti` is the issuer's. It is never on 8, where nothing verified, and never on 1 to 4.
- **The audience only on 7 and 9.** The audience member holds the receiver's own audience ([0039](0039-the-receiving-gate-records-the-verified-caller.md#decision)). Only on 7 and 9 has the audience check passed. On 6 the token's audience is not the receiver's own, so the member is not carried.
- **The actor is `unknown` with type 0 on 1 to 6 and on 8.** No canonical name was established.
- **Reason 7 has two cases.**
  - **A subject that is not on the issuer's list.** Its signature verified, but it is not a listed caller, so it has no canonical name. The actor is `unknown` with type 0. The issuer and the `jti` are carried.
  - **A listed caller that is not allowed at this door or for this tenant.** The caller verified and has a canonical name. The actor is that name with type 4, as on an accepted record.
- **The actor is the canonical name with type 4 on 9.** A policy is asked only about a caller that verified.

Open: whether a refusal for a tenant names that tenant in `metadata.tenant_uid`. 0039 says a gate knows no tenant, and a refusal "for this tenant" means the gate knows one. Until it is decided, a gate record names no tenant ([0025](0025-a-record-with-no-tenant.md)).

### What this does to the words of 0039

| 0039 says | Now reads |
|---|---|
| Decision, "**A refusal names no verified caller.** A token that did not verify has no canonical name, so a refusal says `unknown` with type 0, as 0004 says for a record that established no subject. It carries a closed reason (the list is below). It names the issuer only when the token's issuer matched an entry of the configured list." | "**A refusal before the caller verified names no verified caller.** It says `unknown` with type 0, as 0004 says for a record that established no subject. A refusal after the caller verified names it, as an accepted record does: the canonical name with type 4, the issuer, and the `jti` and the audience where present. Each refusal carries one of the nine closed reasons of 0042, and the members 0042 lists for that reason." |
| What the gate owners' answers fix, "The closed reasons a gate gives are: no token, a malformed token, an issuer not on the list, a signature that does not verify, a token outside its lifetime (expired, not yet valid, or longer than the issuer's cap), a wrong audience, and a caller not on the list." | "The closed reasons a gate gives are the nine of 0042: the first six as before, then a caller not allowed at this door or for this tenant, the gate could not check, and policy denied." |
| What the gate owners' answers fix and question 4, "Every refusal is recorded." | "Every refusal for one of the nine reasons of 0042 is recorded. The gate's other refusals (the policy service unavailable, a rate limit, not ready, a body too large, an upstream failure) are not audit records. They stay in the gate's operational log." |

The rest of 0039 stands: the class, the emitter, the window, the flood fallback and the retention.

## Built and planned

Nothing of this record is built. It waits on what 0039 waits on. The writer's change below is planned: today's writer refuses a record whose actor is `unknown` from a gate project's emitter, with the reason `emitter`, because the actor is not the emitter.

## The gate owners' choices

Each question has its options and their pros and cons. The owners of the gate answered all three on 2026-12-17. The chosen option is in bold.

### 1. The gate could not check

The issuer is on the list, and the gate holds no recent key set for it.

| Option | Pros | Cons |
|---|---|---|
| A. Map it to "a signature that does not verify" | No new reason. The list stays at seven | It blames the caller for the gate's own outage. A reader that looks for forged tokens sees an outage, and an outage looks like an attack |
| **B. A reason of its own** | The record says what happened. The caller is not blamed. A reader tells an outage from a bad token | One more reason for the product's catalogue and its readers |
| C. No record, only the gate's log and a metric | An outage does not fill the audit log | It breaks "every refusal is recorded". The call was refused, and the log would not say so |

Decided: **B** (the gate owners' choice, 2026-12-17). The refusal is the gate's own unavailability, and the record says so. It names the issuer and carries no `jti`.

### 2. A refusal after the caller verified

The token verified, and the caller is not allowed at this door or for this tenant.

| Option | Pros | Cons |
|---|---|---|
| **A. Name the verified caller: the canonical name, type 4, the issuer, and the `jti` and the audience where present** | The log says who was refused, from what the check established. The record has the shape of an accepted record | A refusal has two forms of actor, by where it failed. A reader cannot assume `unknown` on every refusal |
| B. `unknown` with type 0, as 0039 says | One form for every refusal | It discards a name the gate verified. A reader cannot tell which workload tried a door it may not use |
| C. The gate's log only | Nothing changes in the record | The name stays outside the sealed log, and it is not evidence |

Decided: **A** (the gate owners' choice, 2026-12-17). A verified name is kept where the log can prove it. The `unknown` rule of 0039 stays for every refusal before the caller verified. Reason 7 widens to "a caller not allowed at this door or for this tenant".

### 3. A refusal by policy, and the gate's other refusals

The gate refuses for reasons that are not about the token: the policy it consults denied the call, the policy service is unavailable, a rate limit, not ready, a body too large, an upstream failure.

| Option | Pros | Cons |
|---|---|---|
| A. None of them recorded | The audit log holds the token check only | The product never sees a call the gate denied. No audit record of the denial exists at all, against [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event) |
| **B. Only "policy denied" recorded** | Every denial of a verified caller is in the log. The operational refusals stay out | The line between what is recorded and what is not must be kept as the gate gains refusals |
| C. All of them recorded | Every refusal in one place | Noise. A rate limit is flood-shaped, and not ready or an upstream failure says nothing about the caller. The log's volume would follow the gate's health |

Decided: **B** (the gate owners' choice, 2026-12-17). A denial by policy is a decision about a verified caller, and no other record of it exists. It carries the reason "policy denied" and names the verified caller, as in question 2. The other refusals stay in the gate's operational log.

## Consequences

- A reader can tell a caller's fault from the gate's own outage: reason 8 is never a bad token.
- A reader sees which verified workload was refused at a door, or denied by policy, by its canonical name in clear.
- A refusal has two forms of actor. `unknown` with type 0 before the caller verified, and the canonical name with type 4 after.
- The gate's product has two more reason words, and the meaning of one widens. Its catalogue gains no new member: the issuer, the audience and the `jti` are 0039's optional members.
- **The writer accepts `unknown` with type 0 from an emitter on its `--workload-emitters` list only on class 6003 with `status_id` 2 (Failure).** That is a gate's refusal before the caller verified. Any other record from that emitter whose actor is `unknown` is refused, as today. A type 4 actor from a listed emitter is already accepted on any status ([record format](../reference/record-format.md#a-verified-workload-caller)). Planned.
- A call that the gate refuses for an operational reason leaves no audit record, only a line in the gate's operational log. The product never saw it either. Open: whether [0004](0004-the-record-format.md#an-audit-record-is-an-ocsf-event)'s "every call is audited, a refusal included" needs its own record for these refusals. This record does not amend 0004.

## Roads not taken

- **Blaming the caller for the gate's outage** (question 1, A). A missing key set is the gate's fault, and a reader must be able to see that.
- **Only a metric when the gate cannot check** (question 1, C). It breaks "every refusal is recorded", and a metric is not evidence, as 0039 says.
- **Discarding a verified name on a refusal** (question 2, B and C). The gate established the name, and the sealed log is where it can be proved.
- **Recording every refusal of the gate** (question 3, C). A rate limit is flood-shaped, and the operational refusals say nothing about the caller.
- **Recording no refusal by policy** (question 3, A). The denial would leave no audit record anywhere.
