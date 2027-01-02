# A customer leaves

When a customer (a **tenant**) leaves, you can stop every use of that customer's keys. You add the tenant to the `AuditErasure` document, and the seal host refuses the tenant's keys from then on. The log stays whole.

**Deleting the keys is planned.** Today the keys are refused, not destroyed. The wrapped keys stay in the table, and the records stay in the log.

## What stops, and what stays

| | After the line is in force |
|---|---|
| New records of the tenant, listed for `evidence` | Refused. The writer keeps no content of them, only a report in `quarantine/` with the size, the digest and the reason `erased` |
| New pseudonyms of the tenant, listed for `pseudonym` | Refused, so a call that needs one fails |
| Records that are already in the log | Stay. The log still verifies |
| Opening an old record | Refused by the seal host for the listed purpose |
| The data keys in the table | Stay, but the seal host opens none of them |

A **pseudonym** replaces a person's name in a record. `evidence` keys encrypt the record content. You can list a tenant for `pseudonym` first and add `evidence` later, when the retention of the evidence has ended.

## Before you start

- **Stop the product from sending records of the tenant.** A record that arrives after the line is refused and its content is not kept. So a wrong line destroys evidence.
- **You cannot take a line back.** A document without a tenant that is listed now is refused. Only a date may be corrected.
- Have two people review the change. The right to write this document belongs to very few people.

## Steps

1. **Add the tenant** to the payload. The tenant id is the same as `metadata.tenant_uid` of the records. Each date is the day on which you decided.

   ```json
   {"default": {"scope": "dev", "tenants": [
     {"tenant": "tenant-1", "pseudonym": "2027-02-01"}
   ]}}
   ```

   Add `"evidence": "2027-03-01"` to the line to stop the `evidence` keys too. The line holds as soon as the document is in force, whatever day it names.

2. **Check and make the document,** with the document in force as `--previous`:

   ```sh
   audit-config render --kind AuditErasure --in payload/audit-erasure.json --seq 2 --scope dev \
     --previous published/audit-erasure.json --out config/audit-erasure.json
   ```

   Expected: exit status 0. The status 3 means that a line of the old document is missing, or that `--seq` is not higher.

3. **Publish it** where the seal hosts read it ([Configure](configure.md#3-publish-it)). Every seal host of the installation reads the same document.

4. **See that it is in force.** Each seal host logs:

   ```text
   "msg":"the list of erased tenants in force","seq":2,"tenants":1
   ```

5. **Watch for records that still come.** If a product sends a record of the tenant, the writer logs `the evidence keys of a tenant are erased and its records still come`, and the reason `erased`. The alert `AuditErasedTenantRefused` covers it. Follow [Handle quarantine](../runbooks/handle-quarantine.md#a-message-of-an-erased-tenant).

A seal host that starts reads only the current document. It cannot see that an earlier line was removed. So the `--previous` check in the review is the protection.

## What was tested

Steps 1 to 5 were run with the 0.36.0 programs against local stand-ins: after the line was in force, a record of `tenant-1` was refused, and its report in `quarantine/` held no content. The refusal of a removed line was run too.
