# 0053. A signature that leaves the product waits for its record

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). It makes one exception of [0050](0050-when-a-product-may-use-an-outbox.md) precise and overtakes none of its words.

## Context

- **[0050](0050-when-a-product-may-use-an-outbox.md) keeps "a token signature" out of an outbox,** as [0005](0005-the-security-class.md) does. Neither says which signatures that covers.
- **Some products sign and store a row about it,** and that row is the only proof that they signed. 0050's rule on where the action lives would let that row wait in an outbox.
- **A signature cannot be taken back.** Whoever holds it can use it, whether or not the row is ever sent. Somebody who controls the product's database could sign and then delete the row.

## Decision

- **A signature here is made with a private key and can be checked by others afterwards.** A code made with a shared secret, such as the one on a webhook, is not one: [0050](0050-when-a-product-may-use-an-outbox.md) decides there. A credential that is made with a shared secret is still an issued credential, and keeps the required call by 0050.
- **Every signature that somebody outside the product will trust uses the required call,** also when the product stores a row with it. The record is held durably before the signature leaves the product.
- **The record may come before the signing.** A product that has another service sign and deliver in one call cannot hold the signature back afterwards. It stores the required record that it asks for the signature, and what is to be signed, before that call, and makes no call without it. The result follows, also a failure. It carries the same correlation id, may be a stored row, and may carry the usage. The service that signs keeps this rule for itself when it reports to audit.
- **When the call fails, the product gives no signature out.**
- **A signature that stays inside the product** may use the outbox, when 0050's rule allows it.

## Consequences

- Signing stops while the product cannot reach audit. This is the price.
- A record of a signature that was then not given out is possible, after a lost answer or a crash. The other way round is not.

## Roads not taken

- **The record may follow later, from the row.** Signing goes on while audit is down. But a signature can then exist for a while with no record, and for ever if the row is deleted.
- **Each product decides for itself.** The log would not say which signatures may be missing.

## Requirement row

| Id | Statement |
|---|---|
| REQ-AUDIT-389 | A product MUST hold back a signature that somebody outside it will trust until its audit record is stored durably. |
