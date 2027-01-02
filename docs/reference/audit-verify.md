# `audit verify`

This page says how the check of a log works: the command, what it checks and the reasons for which it refuses a log.

The decisions are in [0009](../decisions/0009-witnesses-and-verification.md) and [0014](../decisions/0014-the-front-the-console-page-and-audit-verify.md). `audit verify` checks a log from the log store alone, with no front, reader or sign-in, and with read-only credentials. It needs no key to read: it needs the keys that the auditor pins.

**What is released.** The check of a log in a local directory with one log key, as `audit-writer verify`, a command of the [audit writer](../../writer/README.md)'s binary. The program `audit` with `audit verify` stays the plan, and this is the form it has until then. The check is in a package of its own (`writer/internal/logverify`) that shares no code with the writer. The rest of this page is the target. A row marked *planned* is not released yet. A [runbook](../runbooks/verify-a-log.md) gives the whole recipe.

## Use

Today:

```
audit-writer verify (--key VERIFIER_KEY | --key-file FILE) [--origin ORIGIN] DIRECTORY
```

*Planned:* `audit verify`, with the same arguments.

| Argument | Meaning |
|---|---|
| `DIRECTORY` | The log's directory: the prefix `<kind>/<log>/` of the project's bucket, as files, [copied](#a-copy-of-a-log-that-is-being-written) with the checkpoints first. The flags come before it. *Planned:* a bucket and a prefix. |
| `--key`, `--key-file` | The verifier key of the log, as a C2SP signed-note verifier key: `name+hex(key ID)+base64(0x02 \|\| SubjectPublicKeyInfo)`. The key must be a P-256 key of signature type 0x02. *Planned:* more than one key, each with the checkpoint size from which it applies. |
| `--origin` | The origin line that the checkpoints must name. Any when empty. |
| `--witness` | *Planned:* a witness key to pin, and the number of cosignatures required |

A log that verifies gives one line on standard output, and exit status 0:

```text
ok: <origin>, <n> entries, root <root>, <n> checkpoints
```

The entries are those of the newest checkpoint, the seal entries among them. The checkpoints are the `checkpoint` object and each `checkpoints/<size>`. When the directory holds entries past the newest checkpoint, the line ends with `(the copy holds later entries, which were not checked)`.

A log that does not verify, or cannot be read, gives one line on standard error and exit status 1. A usage error, a verifier key that does not parse among them, is exit status 2. *Planned:* the result as data.

## What it checks

1. **The key** parses, is P-256, has signature type 0x02, and its key ID matches the key.
2. **The history** of `checkpoints/<size>`, with the closed reasons of [log layout](log-layout.md#what-a-reader-checks).
3. **The newest checkpoint** is the largest size of the history, and the `checkpoint` object is one more checkpoint of it.
4. **The tree.** The tiles give the tree hash of the first `<size>` entries for each checkpoint, and each checkpoint is consistent with the next. Every entry of every bundle hashes to its place in the tiles.
5. **The signatures.** Every line of the log key on a note is checked, not only the first.
6. **The cosignatures** (*planned*): each is checked against a pinned witness key, and the number required is met.

It never reads the search index, the writer's state or the store.

It takes the extension lines of a checkpoint, such as the epoch of a writer under a lease. It reads the objects that the newest checkpoint needs and no others, so what a stopped or stale writer left past the log does not change the result. It reads regular files in real directories: a symbolic link, a pipe or a device below the log's directory is refused and not opened. A file of a blob driver over a directory that was left half written (`checkpoints/.tmp-…`) is no object of the log and is passed over. It is the same check for a `usage` log, with the verifier key of that log: one key, another name.

## A copy of a log that is being written

The writer writes the entry bundles and hash tiles of a batch, then `checkpoints/<size>`, then replaces `checkpoint`. It never removes an object of a log, and replaces none but `checkpoint`. So copy in two steps: **`checkpoint` and `checkpoints/` first, then `tile/`**. Each checkpoint copied then has its tiles, and entries written in between are later entries, which are not checked. In the other order, or in one copy of the whole prefix that downloads in parallel, a checkpoint can be newer than the tiles copied: that is the reason `.missing`, never a hash or a signature reason.

## What it does not do

- It does not open a record. A record opens only for a caller that the `seal` block lets open it ([0011](../decisions/0011-evidence-encryption-and-pseudonyms.md)). A log verifies after its records stop opening.
- It does not trust a key because it is in the bucket. The auditor gives the key.
- It does not claim that an installation meets a standard.

## Related commands

| Command | State | What it does |
|---|---|---|
| `audit read` | planned | Reads and opens records from a bucket, for a caller that the `seal` block allows |
| `audit search` | planned | Builds a local SQLite index from the log and searches it |
| `audit reindex` | planned | Rebuilds the index of the scope or of some of its partitions |

## Errors

A usage error names the argument. A refusal of a log names a closed reason and the path of the file at fault, and never a value of a record:

```text
audit-writer verify: refused: <path>.<reason>
```

### Closed reasons

| Reason (suffix of the path) | Meaning |
|---|---|
| `.missing` | A file that a checkpoint needs is not in the directory. The line goes on: `copy the log again: checkpoints first, then the tiles`. |
| `.signature` | The checkpoint does not open with the key |
| `.entry` | An entry of the bundle does not hash to its place in the tiles |
| `.hash` | The hash tile does not fit the entries and the signed root. Named on a `checkpoint` file: the files do not lead to the root it signs. |
| `.inconsistent` | The root of the checkpoint is not the tree hash of the first `<size>` entries |
| `.fork` | Two checkpoints of one size name different roots |
| `.format` | The text is not a tlog-checkpoint with an origin, or the bundle is not as many entries as its name says |
| `.origin` | The origin differs from the one of the `checkpoint` object, or from `--origin` |
| `.size` | The size in the text is not the size in the name |
| `.name` | A name in `checkpoints/` is not a size, or is a directory |
| `.length` | The file is longer than the limit |
| `.type` | The path is a symbolic link or no regular file, or a directory of the path is not a directory |

The same files always give the same refusal. To name the file of a damaged hash tile, the command makes the tree again from the entry bundles, which takes memory for each entry; it does so only after a check has failed.
