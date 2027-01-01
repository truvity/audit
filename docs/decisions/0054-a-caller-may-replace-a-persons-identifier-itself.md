# 0054. A caller may replace a person's identifier itself

Status: accepted, 2027-01-02 (the owner's decision, 2027-01-02). It adds a way to [0052](0052-audit-receiver-the-service-every-product-reports-to.md) and overtakes none of its words.

## Context

- **[0052](0052-audit-receiver-the-service-every-product-reports-to.md) lets a person's identifier travel to the receiver,** which replaces it by a pseudonym under the key of the installation's seal host.
- **Some products hold a pseudonym key of their own.** They replace the identifier before anything leaves the process, and destroy that key when a customer or a site leaves. With 0052 alone they would have to send the plain identifier, give up that key, and change every pseudonym.
- **The contract has no place for a ready pseudonym.** `Subject.value` is always the plain identifier.

## Decision

- **A new field `pseudonym` of `Subject`.** A call carries either `value` or `pseudonym`, never both and never none (`invalid_argument`, reason `schema`, path `subject`). `kind` stays required.
- **The form is the one of [0011](0011-evidence-encryption-and-pseudonyms.md):** `p1.<YYYYMM>.<22 characters>`. The month, in UTC, must be that of the record's time, with two minutes of tolerance at its edge. For a stored row that is sent later, the record's time is its `occurred_at` ([0046](0046-an-event-may-say-when-it-occurred.md)), so a row made on the last day of a month is good in the next one. Anything else is refused.
  - A repair has today's time, while its row may hold only the old pseudonym and not the identifier. So with `original_id` set, the month may also be that of the old id's time ([0050](0050-when-a-product-may-use-an-outbox.md)).
- **The way to make one is public:** the input of the keyed hash (scope, tenant, kind, identifier, each with its length in front), the cut to 128 bits and the form, as a function of the thin client and as a file of test values from identifier to pseudonym. A product that made its pseudonyms with audit's library then makes the same ones.
  - The scope is part of the input. The caller's scope must be the receiver's, which the receiver shows on its health port.
- **The server writes it as it is,** and asks no key host. A receiver without a pseudonym key host therefore serves such a caller.
- **The same in the library and in the server inside the process.** A server in the process may also keep a key host of its own, as today.
- **The key is the product's.** The product says which label and key it uses, destroys the key itself, and answers for finding the person behind a pseudonym. audit's list of erased tenants does not reach that key.
- **A product chooses one way for each kind of identity and keeps it.** A change breaks the link between a person's old and new records, so it is said in the product's changelog.

## Consequences

- A product that holds such a key keeps its promise that no plain identifier leaves it, and its records do not change with the move to the receiver.
- The receiver sees fewer real identifiers.
- audit checks the form and not the truth: a product could send a made-up pseudonym. It could send a made-up identifier before.
- One more field in the contract, the library in two languages, and the conformance kit. The writer and the record format do not change.

## Roads not taken

- **Every product sends the plain identifier.** One way for all. But a product that keeps it to itself today would show it to one more program, and lose the means to erase it alone.
- **Every product makes its own pseudonyms.** No identifier would reach the receiver. But each product would need a key, a key host and the rules of 0011 in its own language.
- **The receiver asks the product's key host.** The receiver would need a right on the keys of each product.
