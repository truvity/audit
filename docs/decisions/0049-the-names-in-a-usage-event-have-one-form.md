# 0049. The names in a usage event have one form in every program

Status: accepted, 2027-01-01 (the owner's decision, 2027-01-01). Partly supersedes [0021](0021-the-identifiers-of-a-usage-event-are-customer-id-product-id-and-organization-id.md): the forms of `customer_id`, `product_id` and `organization_id` are narrower. Partly supersedes [0022](0022-the-usage-envelope.md): the forms of the names in a usage event are narrower. Partly supersedes [0023](0023-the-fields-of-the-configuration-kinds.md): the forms of a meter's name and unit in a `Meter` document are narrower. Built.

## Context

- **One name passes through several programs.** A product names a meter and a customer. The emitter and the writer check them, a `Meter` document declares the meter, and a program that counts or limits the use reads both again.
- **The programs do not agree today.** A `Meter` document may name a meter with capitals, `:` and `/`, and with 256 characters. The emitters refuse that name. A unit may have 64 characters at the emitter and 32 in the document. So a reviewed document can declare a meter that nobody can ever send.
- **A log cannot be corrected.** After the first production record a name that is too wide stays valid for as long as the log is kept.

## Decision

**Each name has one form. Both emitters, the writer and the configuration loader hold to it, and one file of accepted and refused values tests them all.**

| Name | Form |
|---|---|
| A meter: the event's `type`, and the name of a `Meter` document | `^[a-z][a-z0-9_.-]{0,63}$` |
| `unit` | `^[a-z][a-z0-9_]{0,31}$` |
| `product_id` | `^[a-z][a-z0-9-]{0,62}$` |
| `customer_id`, `organization_id` | 1 to 128 characters of `[A-Za-z0-9._:+=@~*-]` |
| `request_id`, `subject` | As before: 1 to 256 characters of `[A-Za-z0-9._:/+=@~*-]` |

- **No name is an e-mail address or holds a pseudonym.** A value with an `@` between two non-empty parts is refused, as before. An `@` at the beginning or the end is allowed.
- **`customer_id` is who pays the product for the use.** It is not the company that an installation is made for. One installation serves one such company, and its logs may name thousands of customers.
- **The file is [`emitter/vectors/usage-names.json`](../../emitter/vectors/usage-names.json).** Another program that reads or writes these names may copy it and test itself with it.

## Consequences

- A meter that a document declares can always be sent.
- A customer's id has no `/`, so it can be one part of a path or of a key in a store.
- **It is a breaking change** for a customer's or an organisation's id with a `/` or more than 128 characters, for a product's id with capitals, `_` or `.`, and for a meter that was declared in the wider form. No production log exists yet.

## Roads not taken

- **The widest form everywhere.** A name with `/` or `:` has to be escaped by every program that puts it into a path, a key or a label.
- **A new name for `customer_id`.** Its name is fixed by 0021 and is right. Only the word for the company of an installation was unclear.
- **The rule in prose alone.** The programs differed although each had it in prose.
