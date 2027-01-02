# Wrap data keys again

Wrap the data keys again with `audit-seal rewrap`, after a recovery key was added or retired. The command comes with the next release.

## Purpose

Give the data keys that exist the recipients of the reviewed settings: after a recovery key was added, or to take a retired one out.

## Preconditions

- The role for rewrapping ([two roles](../../seal/README.md#two-roles)), and no more. Over DynamoDB it has `dynamodb:ConditionCheckItem` on the table of the wraps.
- No import of wrapped keys into the store is unfinished: `rewrap` stops, says so and changes nothing while one is.
- The [settings file](../../seal/README.md#the-settings-file) names the recipients as they are to be: review that change as you review the seal host's flags, and give the seal host the same recovery keys first, or it goes on making data keys without them.
- A ticket that says why.
- The settings file, the recovery key files and the erasure directory are root's and not writable by others, as the administrator installed them.
- The installation uses the `awskms` key driver: `software` is [refused](../../seal/README.md#what-a-command-does-not-take).

## Before you start

- **Back up the store of wraps.** A wrap that is removed comes back only from a backup.
- **The installation's own wrapping key is never removed**, and neither is a recipient that the settings list.
- **Keys of erased tenants are left alone.** Nothing is written for them and nothing is removed.

## Steps

1. **See what would change.** This opens no key, writes nothing and makes no record.

   ```
   audit-seal rewrap --config /etc/audit/operator.json
   ```

   Expected: each recipient of the settings with the number of wraps to write, and each recipient that is not in the settings, by label. Verify that the labels are the ones you expect: a recovery key's label is its fingerprint, which the seal host logs at its start.

   Read the lines that start with `named for removal and STAYS` and `BAD wraps` ([what they mean](../../seal/README.md#what-rewrap-counts)). With a bad wrap `--remove` is refused: find where it came from, restore it from a backup of the wraps or take it out of the store, and run this step again.

2. **Add first.** Run it without `--remove`, also when a recipient is to be retired.

   ```
   audit-seal rewrap --config /etc/audit/operator.json --yes --reason drill --ticket OPS-1234
   ```

   Expected: `written: N, removed: 0`, exit 0. Run step 1 again: `wraps to write or remove: 0`. If the command ended with `changes are still to be made`, read its warnings: a wrap it could not open or did not trust was left as it was.

3. **Try a restore with the new recovery key** on a copy of the wraps, after a recovery key was added.

4. **Only then remove, in a second run.** Name the retired recipient with `--remove LABEL`, once for each; without it a recipient stays. The order matters because a wrap that is well formed and wrong is found only by a restore with its private key, and after a removal there may be no other recovery wrap to fall back on.

   ```
   audit-seal rewrap --config /etc/audit/operator.json --yes --reason drill --ticket OPS-1234 --remove LABEL
   ```

   Expected: `written: 0, removed: M`, exit 0. If it says that wraps `STAY`, the recipient named for removal is **not** gone: do not record it as retired.

## Afterwards

- Take a new backup of the wraps. An old backup still holds the removed wraps: a retired private key opens those copies.
- Check that the operator log holds both records.
