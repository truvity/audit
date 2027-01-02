# A good log, a changed log

A copy of a log is a folder of files. This page checks a small log with `audit-writer verify`, then changes one bit of it and checks it again.

The check needs the folder and the public key of the log. It needs no network, no cloud account and no key that opens a record.

## The example log

The folder [`docs/examples/log`](https://github.com/truvity/audit/tree/master/docs/examples/log) of the repository holds it:

- `log.vkey`, the public key of the log (also called the verifier key);
- `audit/main/`, the files of the log: the entries, the hash tiles and the signed checkpoints ([log layout](../reference/log-layout.md)). A checkpoint is a signed statement of how many entries the log has and of one hash over all of them.

The name of the log is `audit.example.com/dev/example/audit/main`. The writer of this repository made it in a test, from made-up records. It holds seven entries: five records, and one entry that the writer adds after each of the two batches. In a record you can read the customer (`acme` or `globex`), the time, the kind of the action as numbers, and how it ended. The rest is encrypted. In this test a stand-in took the place of the program that holds the keys, and its keys were thrown away, so nobody can open these records.

## What you need

- `audit-writer` 0.36.0 or newer ([how to install](../guides/install.md), or the files of the [releases](https://github.com/truvity/audit/releases));
- a copy of the repository, and the folder `docs/examples/log` as your current folder.

The folder is on the `master` branch. No release holds it yet: the tag `v0.36.0` does not. So clone the repository and stay on `master`:

```bash
git clone https://github.com/truvity/audit
cd audit/docs/examples/log
```

## The good log

```sh
audit-writer verify --key-file log.vkey --origin audit.example.com/dev/example/audit/main audit/main
```

```text
ok: audit.example.com/dev/example/audit/main, 7 entries, root vUQ7xzICXM8k5tebl6d5hIjSK9Pp7xRAi2Yacfx5j80=, 3 checkpoints
```

Exit status: 0.

The three checkpoints are the file `checkpoint` and the two files in `checkpoints/`.

## After one changed bit

Copy the log, then change the lowest bit of byte 101 of the file with the entries. That byte is in the first entry.

```sh
cp -r audit/main changed
f=changed/tile/entries/000.p/7
byte=$(od -An -tu1 -j100 -N1 "$f" | tr -d ' ')
printf "\\$(printf '%03o' $((byte ^ 1)))" | dd of="$f" bs=1 seek=100 conv=notrunc status=none
```

Now check the changed copy.

```sh
audit-writer verify --key-file log.vkey --origin audit.example.com/dev/example/audit/main changed
```

```text
audit-writer verify: refused: tile/entries/000.p/7.entry
```

Exit status: 1.

The answer names the file and the reason: an entry in it no longer matches the hash that the signed checkpoint covers ([all reasons](../reference/audit-verify.md#closed-reasons)). Delete the folder `changed` when you are done.

## With the name of another log

The files are unchanged, but you ask for a different log.

```sh
audit-writer verify --key-file log.vkey --origin audit.example.com/dev/other/audit/main audit/main
```

```text
audit-writer verify: refused: checkpoint.origin
```

Exit status: 1.

## What `ok` does not tell

- **That every action was reported.** The log holds what reached the writer.
- **That nobody with the signing key rewrote it.** Whoever holds that key can write another history that verifies. A checkpoint that you kept from an earlier run shows this ([keep a checkpoint](../runbooks/verify-a-log.md#keep-a-checkpoint-for-the-next-run)). An outside witness, which signs the log too, is planned.
- **That the copy is the newest state.** A log that was cut back to an older checkpoint verifies, because that state was signed too.
- **That every older file is still there.** The command reads the files that the newest checkpoint needs.
- **That a record can be opened.** Nothing is opened.

Take the public key from somewhere other than the place where the log is kept. To check a log of your own, follow [verify a log](../runbooks/verify-a-log.md). For the limits of audit as a whole, read [what is protected](../what-is-protected.md).
