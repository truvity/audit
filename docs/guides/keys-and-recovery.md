# Keys and recovery

Set up the key that wraps the data keys, the key that signs the log, and a recovery key. Do this before the first record, because a data key made before the recovery key never gets it.

## The keys

| Key | What it does | Where it lives |
|---|---|---|
| Wrapping key | Encrypts (**wraps**) each data key before it is stored | AWS KMS |
| Log key | Signs every checkpoint of the log | AWS KMS |
| Data keys | Encrypt the records, one set for each tenant | Only wrapped, in the DynamoDB table |
| Recovery key | Also receives every new data key, so that the records do not depend on the wrapping key alone | With a person, outside audit |

A **tenant** is one customer of your product.

**Without a recovery key,** every data key is wrapped for the wrapping key alone. If that key is deleted or lost, no record opens again. The log still verifies, but nobody can read the sealed content.

**Without the table of wrapped keys,** nothing opens either, with or without a recovery key. See [Restore](restore.md).

## 1. Make the two KMS keys

audit never makes a KMS key. Make both yourself:

```sh
aws kms create-key --key-spec ECC_NIST_P384 --key-usage KEY_AGREEMENT
aws kms create-alias --alias-name alias/example/audit/wrapping --target-key-id <the key id of the first command>
aws kms create-key --key-spec ECC_NIST_P256 --key-usage SIGN_VERIFY
aws kms create-alias --alias-name alias/example/audit/log --target-key-id <the key id of the third command>
```

The seal host finds the keys by the alias `alias/<prefix>/<purpose>`, with the prefix of `--kms-alias-prefix`. Or name a key with `--kms-key wrapping=KEY` and `--kms-key log=KEY`.

The seal host's role needs `kms:DescribeKey`, `kms:GetPublicKey` and `kms:DeriveSharedSecret` on the wrapping key, and `kms:GetPublicKey` and `kms:Sign` on the log key. Nobody else should hold these rights. Who holds the signing key can sign another log.

Check it: `aws kms describe-key --key-id alias/example/audit/wrapping` shows the key spec `ECC_NIST_P384`.

## 2. Make a recovery key

Make it on a machine that is **not** the seal host. audit never makes it and never holds its private half.

```sh
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384 -out recovery.key
openssl pkey -in recovery.key -pubout -out recovery.pem
```

- `recovery.key` is the private half. Keep it offline, as carefully as the wrapping key: whoever has it can open records. It also counts as trusted to make data keys.
- `recovery.pem` is the public half. It is not a secret. Give it to the seal host.

Use a passphrase or a hardware token as your own rules require. audit does not care how you keep the private half. It accepts only an EC key on P-384, as one `PUBLIC KEY` block in a PEM file. You may give up to 8 recovery keys.

## 3. Start the seal host with it

Copy `recovery.pem`, and only this file, to the seal host, and put it in place:

```sh
sudo install -d -m 0755 /etc/audit
sudo install -m 0644 recovery.pem /etc/audit/recovery.pem
```

Add `--recovery-key /etc/audit/recovery.pem` to `audit-seal serve`, once for each recovery key ([Install](install.md#4-start-audit-seal)). A start needs one of `--recovery-key` and `--no-recovery-key`. `--no-recovery-key` is only for a test installation whose records you may throw away.

Check it: the log names each key by its fingerprint.

```text
"msg":"a recovery key is given: new data keys are wrapped for it; data keys made before do not get it","recipient":"<fingerprint>","file":"/etc/audit/recovery.pem"
```

Write the fingerprint down with the place of the private half.

The seal host refuses to start, and names the file, when the file cannot be read, holds a private key, is not a P-384 public key, names the same key twice, or is the host's own wrapping key. If it says that the file holds a private key, take the file off the host and treat that key as exposed.

Every replica of one installation must name the same recovery keys.

## 4. Keep the public half of the wrapping key

A restore with the recovery key also needs the public half of the wrapping key that made the wraps. Print it once and keep it outside the account or machine of the seal host:

```sh
audit-seal wrapping-key --key-driver awskms --kms-alias-prefix example/audit > wrapping-key.pem
```

Expected: a `PUBLIC KEY` block in the file, and the key's fingerprint on standard error. The command makes no key.

## 5. What a recovery key can do today

**No released command opens a record with the recovery key.** The key lets a later restore work. Give it now, because you cannot add it to data keys that were made without it.

From 0.37.0 on there are two commands for an operator: `audit-seal rewrap` wraps the existing data keys again for a recovery key that you added or took away ([runbook](../runbooks/rewrap-data-keys.md)), and `audit-seal open` opens one record with cloud roles and the running seal host ([runbook](../runbooks/open-an-entry.md)).

A recovery key that you remove from the list stays on the data keys made while it was listed.

## What was tested

Step 2 and the recovery key lines of step 3 were run with the 0.36.0 programs, with the software key driver and DynamoDB Local. So was the refusal of a file with a private key, and `wrapping-key` with the software driver. The AWS commands were not run.
