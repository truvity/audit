# 0022. The usage envelope: one version byte, 4-byte big-endian lengths, a count, at most 64 events

Status: accepted, 2026-11-30 (the maintainer's decision, 2026-11-30). Partly superseded by [0049](0049-the-names-in-a-usage-event-have-one-form.md): the forms of the names in a usage event are narrower.

## Context

The transport carries a message as an id and an opaque payload ([emitters](../reference/emitters.md#the-message)). Until the usage part was built, the payload was the security record alone, a bare record, which is RFC 8785 JSON and begins with `{`. [0006](0006-the-usage-class.md) puts the security record and its usage events into one message, and the emitters page fixed only the outline of the payload that carries them: a version byte that is not `{` (`0x01` for the first form), then the record and the events, each one length-prefixed. It left the exact form to step 2 of [the plan](../plan.md).

The form is permanent. A message sits in a spool, a JetStream stream or an SQS queue, and the writer of every later release reads it. The Go and Rust emitters must write it to the same bytes, and the writer must read it without guessing.

The usage part also needs three choices that the records leave implicit: whether an amount may be negative, what the `subject` of an event is when the product gives no key, and what its `source` is.

## Decision

### The envelope

A message with at least one usage event has this payload:

| Bytes | Holds |
|---|---|
| 1 | The version, `0x01` |
| 4 | The length of the security record, an unsigned big-endian integer |
| that length | The security record |
| 4 | The count of usage events, an unsigned big-endian integer |
| for each event: 4, then that length | The length of the event, an unsigned big-endian integer, then the event |

- **A message without usage events is the bare record,** byte for byte as before the usage part. An event whose usage part produces no event, such as a failure that no meter records ([0007](0007-meters.md)), is a bare record too.
- **At least one event.** A count of zero is refused: an envelope always carries usage.
- **At most 64 usage events in one message.** The emitter refuses a usage part of more than 64 uses, and the writer refuses an envelope whose count is above 64.
- **Each frame is within 16 KiB.** The record and each event are 1 to 16,384 bytes. A length of zero or above the bound is refused.
- **Nothing is guessed.** A reader refuses an unknown version byte, a length that runs past the end, a count that disagrees with the frames that follow, and trailing bytes after the last event.

### Three choices of the usage event

- **E1. An amount is a signed integer for counts and gauges alike,** within plus or minus (2^53 - 1), the integer bound of a record ([0004](0004-the-record-format.md)). A negative count is a correction the product chooses to emit. The emitter does not refuse it.
- **E2. The `subject` is the event's tenant** unless the product gives an aggregation key of its own within the tenant. With neither, the event has no `subject`.
- **E3. The `source` is the emitting component's name alone,** as the emitter is configured with it, and not `<component>@<scope>`. The scope is the log's and is known to every reader of it.

## Consequences

- The emitters build the envelope in one function each (Go `EncodePayload`, Rust `encode_payload`) and read it in one (`SplitPayload`, `split_payload`). The writer reads it with the same function. The usage vectors fix its bytes and the payloads a reader refuses ([emitter vectors](../../emitter/README.md#the-vectors)).
- The members of a usage event are bounded ids, a meter name and the component's name, so an event is at most a few KiB and a message of a 16 KiB record and 64 events stays under SQS's 256 KiB. The frame bound of 16 KiB is the record's, applied to every frame alike.
- A product that needs more than 64 measurements for one action splits them over audited actions of their own, each with its own security record.
- A later form takes the next version byte. A writer that reads version 1 refuses a version it does not know, rather than misreading it.
- The requirement rows REQ-AUDIT-240 to 242 carry the rules of the envelope.

## Roads not taken

- **F2: frames to the end of the payload, with no count.** Simpler to write, but a payload cut exactly at a frame boundary still parses, with one event fewer, and cannot be told from a shorter message. The transport keeps payloads whole, but the form is permanent, and the count costs four bytes.
- **F3: variable-length integers (protobuf-style varints) for the lengths.** Two or three bytes smaller per frame, which is nothing beside a 16 KiB record. An overlong varint gives a second encoding of the same payload, so both languages would have to refuse non-minimal forms alike, and the vectors would have more to pin.
- **No cap on the events of a message.** The count field and the transport's own limit would be the only bound. A message's size would then depend on the transport it happens to use, and the writer could not bound the work of one message.
