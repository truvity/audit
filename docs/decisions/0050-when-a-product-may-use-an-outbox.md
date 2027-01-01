# 0050. When a product may use an outbox

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Partly supersedes [0006](0006-the-usage-class.md), [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) and [0046](0046-an-event-may-say-when-it-occurred.md) ([which words](#which-words-it-overtakes)). The library and writer part is built (see [Built and planned](#built-and-planned)). Partly superseded by [0052](0052-audit-receiver-the-service-every-product-reports-to.md): only a row that is wrong is marked and not tried again, and `original_id` may also name a row whose content a person had to correct.

## Context

- **The outbox is allowed today by what the effect is.** [0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md) and [0046](0046-an-event-may-say-when-it-occurred.md) allow it for an effect that cannot be undone. Any other effect needs the required call.
- **What matters more is where the effect lives.** When the action is a row in the product's own database, the action and the outbox row commit together or not at all. A required call beside that commit cannot be as exact: one of the two can happen without the other.
- **A late row is lost without a sign.** `SendMessage` does not look at the clock. The transport takes a message of any age, the relay marks the row sent, and the writer quarantines it as `stale` after 14 days. No tool sends it again, and a use in it is never counted.

## Decision

### The rule and its exceptions

- **A product may write its record into its own database and send it later, if the action itself is a row of that database and the outbox row goes into the same transaction.** It does not matter whether the effect can be undone. A paid call to a vendor counts when its result is stored as a row and the outbox row goes with it.
- **An action that writes nothing there keeps the required call.**
- **These keep the required call, row or not:** a grant, an issued credential, a token signature, a PIN release and a read of the log, as [0005](0005-the-security-class.md) lists them. A use that such an action carries goes in that call. For these, no record must mean no effect.
- **A revocation never waits for the log.** It may write an outbox row, or keep the wait-never-fail call.
- **Best-effort facts,** such as a refusal, are unchanged.

**What the product gains:** its action does not depend on the transport, the emitter or the `seal` host being up, and the action and its record cannot come apart.

**What is lost:** whoever controls the product's database can delete a row before it is sent, or change it, and the log shows nothing. With the required call the record had left the product before the action was done.

What reduces it, and does not remove it:

- the exceptions above;
- a short wait, watched by the alert after one hour;
- database rights: the application inserts, only the relay removes a sent row, and a person's change is logged by the database;
- the product's own comparison of its actions with the log, which is its work and no part of audit.

### Audit records and usage events

The rule is the same for both, and so are the age limit and the handling of a row. Usage differs in two points: it counts in a period, and [a gauge sample is not repaired](#how-a-person-repairs-a-row).

### A row that is too old

**`SendMessage` (`send_message`) refuses a message whose id is more than 13 days behind the emitter's clock,** with a reason of its own: `too_old`, path `message_id.time` (the name is settled with the code).

- The age is in the id. A UUIDv7 begins with its time, and the call already reads it. The record's time is within two minutes of it ([0034](0034-a-product-supplies-the-message-id-and-quota-admission-is-not-audits.md)), so the payload need not be opened for the age.
- 13 days is the bound of [0046](0046-an-event-may-say-when-it-occurred.md), one day before the writer's 14. A relay that builds from a plain row is already refused there (`occurred_at`, path `occurred_at.past`). It treats both refusals alike.
- A queue that holds a message for more than a day can still bring it past 14 days. The alerts come long before that.

### What the relay does

- **A row older than one hour raises an alert.** A row that is still unsent at 10 days raises a second one.
- **A refused row is kept, marked and alerted,** until a person repairs it or writes it off. The relay does not try it again, and goes on with the other rows.
- **A relay never deletes an unsent row and never drops one in silence.**
- **A wrong clock can refuse good rows.** When the emitter's clock ran ahead, a person corrects it and puts the marked rows back as unsent. They keep their ids, and no repair is needed.

### How a person repairs a row

**A repair is a new message, with a new id and today's time, that names the old id in one new field, `original_id`.**

- **One field carries both facts.** The old id is a UUIDv7 made at the action ([0035](0035-the-message-id-is-made-when-the-message-is-built.md), [0046](0046-an-event-may-say-when-it-occurred.md)), so its time is the true time of use, to within two minutes.
- The caller sets it in the emitter's event. The emitter writes it as `data.original_id` of each usage event and as `original_id` of the product object, beside `lost`. It refuses a value that is not a canonical UUIDv7 older than the new id.
- `data.request_id` keeps what it held.
- The product makes the new id once and writes it into the row before it sends, so a repair that is sent twice is stored once. A row therefore keeps what is needed to build the event again.
- **The use counts in the period in which the repair is recorded.** The old time stays readable in `original_id`, and the product may show it as a late line. audit closes no period ([0007](0007-meters.md)).
- **A use counts once.** The old message may have reached the log although the relay never learnt it. A person looks for the old id before a repair, and a reader of the usage log does not add a repair whose `original_id` is already there.
- **A gauge sample is written off, not repaired.** An old absolute value with today's time would read as the newest one.

The relay still makes no new id and no new message. A repair is a person's act.

### Rows of an erased tenant

The exit of [0048](0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md#the-order-of-an-exit) begins with "the product stops sending". With an outbox that means: **stop the actions, send every waiting row of the tenant, and only then add it to the list.**

- After the `evidence` keys are erased, a row that still waits is not sent. The writer would refuse it as `erased` and keep no content, while the relay would see success. A person writes it off. The person may delete it, as part of the product's own erasure.
- While only the `pseudonym` keys are erased, a built message, or a row that names no person, is sent as usual. A plain row that names a person is refused by the seal host, and a person repairs or writes off that row.

### Order and repeats

- **Rows may go out in any order.** The writer asks for none, and each record holds its own time.
- **A row that is sent twice is stored once,** because the writer remembers ids for 14 days and the emitter accepts no message older than 13 ([0029](0029-the-writer-writes-the-usage-log-first-and-holds-what-a-crash-split.md) for a batch that a crash split).

### Which words it overtakes

| Record | Words | Now |
|---|---|---|
| 0006 | "The operation that produces it uses the required call [...] **it fails when the record is not accepted.** The operation did not happen." and "The write fails if the record cannot be stored. A full spool, an absent transport and a writer that refuses are errors of the operation" | True for an action that may not use an outbox |
| 0034 | "**The required call stays the rule** for a product whose effect can be undone or repeated. It records the use before the effect, and the operation fails when the record is not accepted" | The rule above |
| 0034 | "**A product whose effect cannot be undone** records the action and an outbox row in one transaction" | A product whose action is a row, but for the exceptions |
| 0034 | "The call checks the frame [...] and never the clock" | It checks the age too |
| 0034 | "The relay must therefore drain a row within 14 days [...] with a margin", "stores one fact for as long as the writer's window, 14 days", "taken until the writer's stale window of 14 days" | 13 days |
| 0046 | "**The required call stays the rule** for an effect that can be undone or repeated." | The rule above |

[0005](0005-the-security-class.md) stands.

## Consequences

- More actions go on while the audit path is down, and more records rest on the product's database until they are sent.
- A stale row is seen where it is, and no longer looks sent.
- `SendMessage` refuses what it accepted before. A queue-loss resend of sent rows ([runbook](../runbooks/writer-or-witness-outage.md#a-product-with-an-outbox)) works for 13 days.
- `original_id` is a new member of both formats. The writer is upgraded before an emitter sends it, because an older writer refuses it. A product's table may not declare a field of that name.
- A repair needs a person, and a tool of the product. audit ships none.

## Roads not taken

- **The outbox only for an effect that cannot be undone,** as before. An action that is a row, and can be undone, keeps a call that can disagree with its commit.
- **The outbox for every action,** grants and signatures too. Whoever holds the database could then use a credential and remove the trace.
- **The age rule in each relay alone.** No change to the library, but every product writes it again, and one that forgets loses uses in silence.
- **A wider window in the writer.** It remembers every id of the window, and 0034 rejected it.
- **A repair that keeps the old id or the old time.** The emitter and the writer refuse both.
- **Two fields, the old id and the true time.** The time is in the id, and two fields can disagree.
- **The old id in `data.request_id`.** That member already holds the operation or reservation id.
- **Counting the repair in the old period.** That period may be closed and billed, and audit has no calendar to say.

## Built and planned

Built: the age check of `SendMessage` in both emitters and in the emitter block (`too_old`, path `message_id.time`); `original_id` in the emitters, the emitter block, the writer and the formats; the pages that say what the emitters and the writer do. The writer and the emitters set the member aside before the schema of the action, so a catalogue made before it takes a repair. The rows are REQ-AUDIT-346, 349 and 350, each `done`.

Planned: the rule of the reader, and the rules that a product keeps. The rows are REQ-AUDIT-345, 347, 348 and 351 to 353, each `planned`.
