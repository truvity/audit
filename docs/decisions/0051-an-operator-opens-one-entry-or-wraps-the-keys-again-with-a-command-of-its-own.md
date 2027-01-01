# 0051. An operator opens one entry, or wraps the keys again, with a command of its own

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Nothing of it is built.

## Context

- **Nobody can read an entry today.** The writer may not open what it wrote, and the reader is not built. The one way left is the recovery key ([0045](0045-every-data-key-has-a-recovery-key.md)), which opens everything and should stay locked away.
- **Two ordinary needs will come before the reader.** Somebody must look at one record, for a fault or for a question of an auditor. And when a recovery key is listed later, or one is replaced, the older data keys must be wrapped again.
- **Both are dangerous.** The first shows personal data. The second decides who can open everything.

## Decision

### Two commands, two roles

- **`audit-seal open` opens one entry. `audit-seal rewrap` wraps data keys again.** Each is a program that a person starts and that ends. Neither is a service, and the running seal host refuses both calls to everybody, as today.
- **Each runs under a role of its own,** which nobody holds by default and which a person takes for at most one hour.

| Role | May | May not |
|---|---|---|
| `open` | use the wrapping key; read the wraps; read the log's bucket; send to the operators' log | write the wraps; write the bucket; sign |
| `rewrap` | use the wrapping key; read and write the wraps; send to the operators' log | read the bucket; sign |

- **The missing rights are the wall.** The key service cannot tell "open a key" from "wrap a key": whoever may use the wrapping key can do both. So the one that reads the log cannot change a wrap, and the one that changes wraps cannot read the log. The same person never holds both roles at the same time.

### The record comes first

- **Before it opens anything, the command sends a record with the required call:** who, which entry, and why. When the record is not stored durably, nothing is opened.
- **The command reports to the receiver of the operators' project,** through the contract of [0052](0052-audit-receiver-the-service-every-product-reports-to.md), like every program. Until the receiver is released it uses the library inside itself, as every program that has not moved. Each role therefore also has the right to send to the operators' log, and to nothing else there.
- **Who** comes from the platform's sign-in and is never typed. **Why** is required: a closed reason (`fault`, `audit_question`, `data_subject_request`, `drill`) and the id of a ticket. Free text is not taken, because it would hold names.
- **Afterwards it sends a second record** with the outcome: opened, refused, or failed.
- **These records go to a log of their own,** a project of the installation that holds the actions of operators alone. A product's log takes records only from that product.
- **The person is a pseudonym,** as everywhere ([0011](0011-evidence-encryption-and-pseudonyms.md)). Until a person can be the actor of a record, the command is the actor and the person is its subject.

### One person is enough, and every use is seen

- **One person may open an entry, alone.** A second person does not approve it first.
- **Every use of either role raises an alert at once,** to people who do not hold the role.
- **Once a day the key service's own log is compared with our records.** A use without a record is an incident. The installation runs this comparison under the role that watches the keys, and not audit itself: audit would otherwise check its own work.

**The honest limit:** whoever holds a role can use the key service without our command, and then no record of ours exists. The command cannot prevent that. The alert and the comparison show it, afterwards.

### What `open` does and does not do

- **One entry for each start,** named by its log and its number. There is no search and no list.
- **It refuses an entry of an erased tenant** ([0048](0048-an-installation-keeps-a-list-of-the-tenants-whose-keys-are-erased.md)), and does not start without the list of them.
- **It compares the content with the readable part of the entry,** and says plainly that it did not prove the entry's place in the log, until the verification is built.
- **The content goes to a new file that only the caller may read,** or to the terminal when asked. It is never written into a log or an error.
- **It protects its memory as the seal host does,** or does not start.

### What `rewrap` does

- **It wraps every data key for the recipients of the reviewed configuration,** never for a key that is typed on the command line.
- **It shows first what would change,** and does nothing without `--yes`.
- **It removes a recipient only when asked by name,** and never the last one.
- **It never brings back a key of an erased tenant.**

### When the log itself is down

The command refuses, because its record cannot be stored. That case is a disaster, and it is the recovery key's: with a written procedure, and a record made afterwards.

## Consequences

- The recovery key is used for disasters only.
- An installation has one more small project with its own receiver, writer, queue and bucket, two roles, an alert and a daily comparison.
- One person can read one entry without asking. Others learn of it within minutes, and not before.
- Opening many entries is slow on purpose. That is the reader's work, when it is built.
- The open question of [0013](0013-access.md), a second check on Open, is about the reader and stays open.

## Roads not taken

- **A second person approves first.** Nobody could read alone. But audit would need a place for approvals, and at night or in a small team nobody is there. An installation that wants it can ask for the approval where the role is given out, and audit need not know.
- **The running seal host opens entries for a role "operator".** A way to open would then be on the network, in the process that holds every key.
- **One command and one role for both.** The person who reads could also add a recipient, and would then keep the means to read everything.
- **No command, only the recovery key.** The strongest key would be taken out for ordinary work.
- **The record into the product's own log.** The product's queue and its list of actions belong to the product.

## Planned

All of it. The rows are REQ-AUDIT-377 to 388 and 390 to 397, each `planned`.
