# Runbooks

What an operator does, step by step. Each runbook has a Purpose, Preconditions, Before you start, Steps and Afterwards, and each step says what to expect and how to check it.

| Runbook | When |
|---|---|
| [Verify a log](verify-a-log.md) | An auditor or a scheduled job checks that a log is intact |
| [Investigate a failed verification](investigate-a-failed-verification.md) | A verification reports a finding |
| [Place and release a legal hold](legal-hold.md) | A matter needs objects kept beyond their retention |
| [Rebuild the index](rebuild-the-index.md) | **Planned:** there is no index yet |
| [Handle quarantine](handle-quarantine.md) | The writer refused messages and kept them whole |
| [Writer or witness outage](writer-or-witness-outage.md) | The write path or a witness is down |
| [Open one entry](open-an-entry.md), comes with the next release | The content of one record is needed: a fault, an auditor's question, a data subject's request, a drill |
| [Wrap data keys again](rewrap-data-keys.md), comes with the next release | A recovery key was added or retired |

**What is released.** The check of a log is [`audit-writer verify`](../reference/audit-verify.md), the form that `audit verify` has until the program `audit` exists. Reading, searching and rebuilding an index are planned. A step that needs something that is not released says so and names what to do instead.

**Safe to do.** Every step that only reads says so. A step that changes something names how to undo it.
