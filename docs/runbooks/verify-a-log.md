# Verify a log

## Purpose

Check, from a copy of a log's files, that the log is intact: its checkpoints are signed by the log key, its history only grew, and its tree matches the tiles and the entries. The person who installs audit uses it to say that the first record arrived and verifies.

Today the command is `audit-writer verify`, the form that [`audit verify`](../reference/audit-verify.md) has until the program `audit` exists. It checks no cosignature: witnesses are planned.

## Preconditions

- **The command,** from a release you trust: `audit-writer` is in the release's image, tarballs and packages. An answer that depended on the operator of the store would not be worth having, so run your own copy.
- **Read-only rights on the log's prefix** of the project's bucket, and the AWS CLI (or another S3 client). The command itself needs no network and no cloud credentials.
- **The log's verifier key** ([below](#get-the-verifier-key)).
- **The log's origin line:** `<host>/<scope>/<project>/<kind>/<log>`, as the `AuditLog` names it.

The rights are these two, for one log:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::BUCKET",
      "Condition": { "StringLike": { "s3:prefix": "audit/LOG/*" } }
    },
    {
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::BUCKET/audit/LOG/*"
    }
  ]
}
```

`BUCKET` is the project's bucket and `LOG` the log's id. A writer with `--blob-s3-prefix` keeps the log below that prefix: put it before `audit/` in both places. Where the bucket is encrypted with a customer-managed KMS key, reading an object also needs `kms:Decrypt` on that key. That key opens the object as the bucket keeps it, and no record inside it.

## Get the verifier key

The verifier key is public: `name+hex(key ID)+base64(0x02 || SubjectPublicKeyInfo)`, where the name is the log's origin line. **Take it from somewhere other than the bucket.** Whoever can write the bucket could otherwise give you a log and a key that agree with each other.

**For a first check by the person who installs,** the writer's log is enough. At each start the writer logs one line for each log, with the message `the log key` and the fields `log`, `origin` and `verifier_key`:

```text
INFO the log key log=audit/main origin=audit.example.com/dev/example/audit/main verifier_key="audit.example.com/dev/example/audit/main+1a2b3c4d+AjBZ..."
```

Take the value of `verifier_key` of the log you check, without the quotes, into the file `log.vkey`.

**An auditor gets it from a second way,** one that the writer and the bucket do not control. Where the log key is a KMS key (`audit-seal --key-driver awskms`), that way is the key service: it gives the public key to a caller with `kms:GetPublicKey` on the log key, and the verifier key follows from it. The log key is found by `alias/<prefix>/log`, or is the key that `--kms-key log=` names.

```sh
aws kms get-public-key --key-id alias/PREFIX/log --query PublicKey --output text > log-key.b64
```

Then make the verifier key, with `ORIGIN` set to the log's origin line:

<!-- verifier-key-recipe -->
```sh
openssl base64 -d -A -in log-key.b64 -out log-key.der
id=$(openssl dgst -sha256 -r log-key.der | cut -c1-8)
data=$({ printf '\002'; cat log-key.der; } | openssl base64 -A)
printf '%s+%s+%s\n' "$ORIGIN" "$id" "$data" > log.vkey
```

The key ID is the first four octets of the SHA-256 of the DER `SubjectPublicKeyInfo`. The `audit` log and the `usage` log are signed with one key under two names, so make one file for each, each with its own origin.

## Before you start

- **A log is verified on its own.** A project has an `audit` log and may have a `usage` log, and where writers run without a lease there is one log of each kind for each writer. Each is a run.
- **Verification opens no record** and needs no key that does. A log verifies after its records stop opening.
- **A rotated log key needs its history.** If the log key rotated, one run takes one key (planned: several keys, each with the checkpoint size from which it applies).
- **The log may be written while you copy it.** The order of the two commands in step 1 makes that safe.
- **`<n> entries` counts more than records.** A batch adds its records and one seal entry, so the first record makes a log of two entries.

## Steps

1. **Copy the log's prefix** into an empty directory, **the checkpoints first and then the tiles**. Use these two commands, in this order, also for a log that looks idle.

   ```sh
   aws s3 cp --recursive --exclude 'tile/*' s3://BUCKET/audit/LOG/ ./audit-LOG/
   aws s3 cp --recursive s3://BUCKET/audit/LOG/tile/ ./audit-LOG/tile/
   ```

   Expected: `checkpoint` and `checkpoints/<size>` files after the first command, a `tile/` directory after the second. Roll back: remove the directory. This only reads the bucket.

   Why the order: the writer writes the entry bundles and the hash tiles of a batch before the checkpoint that covers them, and it never changes or removes one. The one object it replaces is `checkpoint`. So every checkpoint that the first command copies has its tiles in the bucket when the second one starts, and entries that came in between are only more than the checkpoint needs. One `aws s3 cp --recursive` over the whole prefix is not surely safe: it lists `checkpoint`, `checkpoints/` and `tile/` in that order, but it downloads in parallel while it lists, so the `checkpoint` it reads can be newer than the tiles it has listed. Do not use `aws s3 sync` to repeat a copy: it decides by size and time whether to fetch a file again, and `checkpoint` is replaced. Copy into an empty directory.

2. **Check it.**

   ```sh
   audit-writer verify --key-file log.vkey --origin ORIGIN ./audit-LOG
   ```

   Expected, one line on standard output and exit status 0:

   ```text
   ok: example.test/dev/example/audit/main, 2 entries, root b2dkfcXMNpn4Xpe7OovsqehAF/8lm0mwJSOgWUx+f6M=, 2 checkpoints
   ```

   Verify: the origin is the one you asked for, and the number of entries is what you expect. Roll back: none.

3. **Read the result.** A log that does not verify gives one line on standard error and exit status 1, with the file and a [closed reason](../reference/audit-verify.md#closed-reasons), such as these (each for a different damage of one log):

   ```text
   audit-writer verify: refused: tile/entries/000.p/2.entry
   audit-writer verify: refused: tile/0/000.p/2.hash
   audit-writer verify: refused: checkpoint.signature
   audit-writer verify: refused: tile/0/000.p/2.missing: the file is not in the copy; copy the log again: checkpoints first, then the tiles
   audit-writer verify: refused: tile/entries/000.p/2.format
   ```

| What you see | What it means | What to do |
|---|---|---|
| `ok: …` | The log in the copy is intact up to the entries named | Keep the line |
| `ok: … (the copy holds later entries, which were not checked)` | The writer wrote while you copied. What the newest copied checkpoint covers is intact. | Nothing, or copy again to check the later entries too |
| `refused: <file>.missing: …` | A file that a checkpoint needs is not in the copy: the copy was made in another order, or was cut short | Copy again into an empty directory, checkpoints first, then the tiles. The same file missing a second time: it is not in the bucket, so investigate |
| `refused: checkpoint….signature` | A checkpoint does not open with your key: the wrong key (the other log's, another installation's), or a damaged or forged file | Check that the key is this log's. With the right key: investigate |
| `refused: <file>.entry`, `.hash`, `.inconsistent` or `.fork` | An entry, a tile or a checkpoint does not fit what the others commit to | Investigate |
| `refused: <file>.format`, `.length`, `.size`, `.name` or `.type` | A file is not what the log's layout says it is, or was cut | Copy again once; if it stays, investigate |
| `refused: checkpoint.origin` | The log is signed with your key but is not the log you named with `--origin` | Check the directory and the origin |
| `the verifier key: …` (exit status 2) | The key text is not a verifier key, or its key ID does not match it | Make the key file again |

   To investigate: stop and follow [Investigate a failed verification](investigate-a-failed-verification.md). Do not repair anything. A line without `refused:` and with exit status 1 is a failure to read, such as a directory that is not there.

## Keep a checkpoint for the next run

A log verifies against itself, so whoever holds the log key can write another history that verifies. A checkpoint that you kept from an earlier run shows that. Keep it where the people who can write the bucket cannot change it.

1. **After a good run, keep one file.** `<n>` is the number of entries in the `ok` line. Keep `./audit-LOG/checkpoints/<n>` under the same name, in a directory of that log only:

   ```sh
   mkdir -p ./kept-LOG
   cp ./audit-LOG/checkpoints/<n> ./kept-LOG/<n>
   ```

2. **In the next run, put it into the new copy** after step 1 and before step 2, in place of a file of the same name if the copy has one:

   ```sh
   cp ./kept-LOG/<n> ./audit-LOG/checkpoints/<n>
   ```

3. **Check the copy** as in step 2, with the same key. `ok` means that the first `<n>` entries are still the ones the kept checkpoint signed, and the line shows at least `<n>` entries. Otherwise:

| What you see | What it means |
|---|---|
| `refused: checkpoints/<n>.fork` or `checkpoints/<n>.inconsistent` | The log has another history than the one you saw. Investigate |
| `refused: <file>.missing: …` | Copy again, and put the kept file in again. The same file missing a second time: the log no longer holds what you saw. Investigate |
| `refused: checkpoints/<n>.signature` | The kept file does not open with this key: the key of another log, or a log key that rotated |

Entries after the first `<n>` are not covered by that file: keep the newest one after each good run.

## What `ok` does not tell

- **That the copy is the newest state.** A log that was cut back to an older checkpoint verifies, because that state was signed too. [A kept checkpoint](#keep-a-checkpoint-for-the-next-run) shows it, as far as you saw the log. Compare also with the records you expect. Witnesses are the planned answer.
- **That every older file is there and unchanged.** The command reads the tiles and bundles that the newest checkpoint needs. Smaller partial ones of earlier batches are not read, and a `checkpoints/<size>` that was removed only makes the number of checkpoints smaller.
- **That a record can be opened.** Nothing is opened here.

## Afterwards

- Keep the line of a good run with the date, and [its checkpoint](#keep-a-checkpoint-for-the-next-run). A later run of the same log must show at least as many entries.
- Planned: a scheduled run that checks each log and records the result as a security record, and the check of the cosignatures.
- What each check is: [`audit verify`](../reference/audit-verify.md) and [log layout](../reference/log-layout.md).
