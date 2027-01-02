# Open one entry

Open the sealed content of one log entry with `audit-seal open`, and leave a record of who did it and why. The command comes with the next release.

## Purpose

Read the sealed content of one entry of a log, and leave a record of who did it and why.

## Preconditions

- The role for opening ([two roles](../../seal/README.md#two-roles)), and no more.
- The installation's [settings file](../../seal/README.md#the-settings-file), with the bucket of the project under `logs`.
- The operator log takes records, and the seal host answers. Without either, nothing is opened; if both are lost, this is the case of the [recovery key](../../seal/README.md#recovery-keys).
- A ticket that says why.
- The settings file, the recovery key files and the erasure directory are root's and not writable by others, as the administrator installed them.
- The installation uses the `awskms` key driver: `software` is [refused](../../seal/README.md#what-a-command-does-not-take).

## Before you start

- **Find the entry's log and number** (the numbers start at 0). The command searches and lists nothing, and takes one entry for each start.
- **The content is personal data.** Decide where it goes and when it is deleted before you open it.
- **Every use raises an alert** to people who do not hold the role. That is expected.

## Steps

1. **Take the role** through your sign-in, so that the session is named after you.

   Verify: `aws sts get-caller-identity` shows `assumed-role/<the role>/<your sign-in name>`.

2. **Open the entry** into a new file, on a machine and in a directory that only you read.

   ```
   audit-seal open --config /etc/audit/operator.json --log PROJECT/audit/LOG --number N \
     --reason audit_question --ticket OPS-1234 --out ./entry.json
   ```

   Expected: exit 0, and the line `the entry's place in the log was NOT proved`. The file has mode 0600. Use `--terminal` instead of `--out` to show it without a file; the output then must be a terminal, and characters a terminal would obey are shown as their numbers.

3. **Read the outcome.**

   | What it says | What it means |
   |---|---|
   | `does NOT agree with the readable part` | The content was written, and it says something else than the clear part of the entry. Treat the log as suspect: [investigate](investigate-a-failed-verification.md) |
   | `the keys of the entry's tenant are erased` | The tenant left; the entry is not opened ([a customer leaves](../guides/a-customer-leaves.md)) |
   | `the entry ends a batch` | A seal entry: it is in clear and has no content |
   | `the entry does not open` | Another scope, another log, changed bytes, or no wrap this key opens |
   | `the record of the outcome could not be stored` | The content may be open. Report it: a first record with no second one is read as `opened` |
   | `could not be stored, so nothing is opened` | The operator log did not take the record. Repair that first |

4. **Prove the entry's place**, if the answer will be used as evidence: [verify the log](verify-a-log.md). The command does not do it.

## Afterwards

- Delete the file when the ticket no longer needs it.
- Check that the operator log holds both records (the second names the entry's `uid`), and say in the ticket what was opened, without copying content into it.
