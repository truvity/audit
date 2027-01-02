# Upgrade

Move to a newer version: in which order to update the programs and libraries, where to read what changes, and what never to run side by side.

All programs and libraries of one release have the same version number. While the version starts with `0`, a release may break compatibility.

## 1. Read the changes

Open the [changelog](../../CHANGELOG.md). Each release has a section, and some have an **Upgrade** part. Read the Upgrade parts of **every** release between your version and the new one, not only of the newest. A part "Upgrade (breaking)" means that you must change something.

## 2. Check before you change anything

- Run `audit-config render` of the **new** version over your documents ([Configure](configure.md)).
- Run `audit-writer check` of the new version with the flags of your writer. It writes nothing.
- In your product's CI, run `audit-writer try` of the new version over your messages ([connect a product](connect-a-product.md#test-your-messages-in-ci)).
- Copy the log and [verify](../runbooks/verify-a-log.md) it, so that you know that it was good before.

## 3. Update in this order

1. **The writer.** A newer writer understands what newer emitters send. An older writer may refuse it, and the message goes to quarantine.
2. **The seal host.** There is no fixed order between the writer and the seal host. Where a release changes both, follow its Upgrade part.
3. **The process that serves the emitter service,** if you have one.
4. **The products,** with the emitter library. Move atoom to the version that the release names in the same step, if your program uses it too.

To go back, use the reverse order: the products first and the writer last. Read the Upgrade part first: a newer version may have written data or records that an older one refuses.

## What never to run side by side

- **Two writers for one project without a lease.** They would write one log. With a lease, one writes and the other waits.
- **Seal hosts of different releases on one table of wrapped keys,** when the Upgrade part of the newer release forbids it. Release 0.31.0 did: an older seal host does not write wraps that the newer one accepts.
- **Two installations with one `--installation` name,** when they share a wrapping key.

## Libraries and images

A Go module is tagged `<module>/vX.Y.Z`, such as `emitter/vX.Y.Z`. A Rust crate is taken from git by the tag `vX.Y.Z`. Change the version of all audit modules of your program together. The images have the tag `X.Y.Z` and no `latest`. Release 0.36.0 moved the images to new addresses (see the [changelog](../../CHANGELOG.md)): change the address together with the version.

## Data

The log is never rewritten by an upgrade. Some releases need a new log or a new table of wrapped keys. Their Upgrade part says so. Keep the old log and its table then: the newer version does not take them over.
