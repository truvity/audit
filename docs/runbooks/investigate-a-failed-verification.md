# Investigate a failed verification

## Purpose

Work out what a failing `audit-writer verify` found, and what to record and fix.

## Preconditions

- The line of the failed run, and the copy of the log that it checked ([Verify a log](verify-a-log.md)).
- Read access to the project's bucket and, for versions, the right to list object versions.

## Before you start

- **Treat it as an incident.** Nothing in a log can be repaired, and that is its point. Record what was found and when.
- **Do not write to the log's prefix.** Not even to "fix" a name.
- **Verification checks one log.** A problem in another project's bucket is not yours, and the two are verified separately.
- **Keep the evidence.** If the findings may be needed, place a legal hold first ([Place and release a legal hold](legal-hold.md)).

## Steps

1. **Read the finding.** A failed check prints one line and ends with the exit status 1:

   ```text
   audit-writer verify: refused: tile/entries/000.p/2.entry
   ```

   The line names one file and a reason, the last part of the path. The check stops at the first finding. Run it again on the same copy to see the same line, and keep the copy.

   | Reason | What to look for |
   |---|---|
   | `.missing` | The file is not in the copy. First copy the log again: checkpoints first, then the tiles. The same file missing a second time: it is not in the bucket. |
   | `.name`, `.type`, `.length`, `.format`, `.size` | A file is not what the log's layout says: cut, too long, a wrong name or not a file. Something other than the writer may have put it there. Copy again once. |
   | `.signature` | The checkpoint does not open with your key. Check first that the key is the one of this log. With the right key this is the most serious finding: only the signing key can sign. If the log key changed, check which checkpoint size starts the new key. |
   | `.origin` | A checkpoint for another log, or the wrong `--origin` |
   | `.fork` | Two checkpoints of one size with different roots. A writer, or someone with its key, signed two histories. Treat as a compromise. |
   | `.entry`, `.hash`, `.inconsistent` | An entry, a tile or a checkpoint does not fit what the others commit to: something was changed, removed or added. With a compliance lock this means a version was written under the same key when the lock was off or in governance mode. List the versions of the object. |

   The full list is in [`audit verify`](../reference/audit-verify.md#closed-reasons). Witnesses and their cosignatures are planned, so there is no cosignature finding yet.

   Verify: you can say which rule failed on which file. Roll back: none. This only reads.

2. **Find who could have changed it.** Read the bucket's access log and the version history of the object. Compare the credentials that reach the bucket with the ones that should: the project's writer, and whatever your lifecycle rules use to delete expired objects.

3. **Compare with another copy.** If a replica or another auditor holds a checkpoint of the same log, or you [kept one](verify-a-log.md#keep-a-checkpoint-for-the-next-run), compare its root with yours at the same size. A witness that does this for you is planned. A mismatch is a split view or a rewrite.

4. **Fix what let it happen.** A role with a delete right, a bucket without the guard, a credential that was not scoped, a lock that was off. Rotate the log key if it may be compromised: the verifier then needs both keys with their sizes.

## Afterwards

Run `audit-writer verify` again over a new copy of the log, and record the incident where your installation keeps incidents. Tell the owners of the tenants whose records the finding covers. Nothing in the log is edited.
