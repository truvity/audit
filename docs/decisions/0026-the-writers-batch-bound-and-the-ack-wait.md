# 0026. The writer's batch bound is 30 seconds, and a JetStream consumer's ack wait must be longer

Status: accepted, 2026-11-30 (the maintainer's decision on the writer's binary, 2026-11-30).

## Context

- **[0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md) asks for an ack wait above a bound.** The JetStream consumer's ack wait must be longer than "the writer's longest bounded batch" ([0002](0002-pieces-and-holders.md)), and the writer refuses to start when it is shorter. Neither record gives the bound a figure.
- **What a batch takes.** A batch closes at 256 messages or 5 seconds after its first ([0008](0008-the-log.md)). It is then validated, sealed record by record at the seal host, written as bundles and tiles, registered in one conditional put of the writer's state, and its checkpoint is signed and written ([writer state](../reference/writer-state.md)). The acknowledgement comes last.
- **Why the ack wait matters.** JetStream delivers a message again when it is not acknowledged within the consumer's ack wait. A message delivered again while its batch is still being sealed is a repeat that the writer drops by its id, but a short ack wait makes such repeats the rule, and with two replicas the switch costs at least the ack wait ([0020](0020-the-writer-moves-here-first-and-reads-nats-jetstream.md#one-active-replica-by-lease)).

## Decision

- **The writer's batch bound is 30 seconds.** That is the batch window of 5 seconds plus a budget of 25 seconds for validating the batch, sealing its records, signing its checkpoint and writing its objects and its state.
- **The writer refuses to start on a consumer whose ack wait is 30 seconds or less.** `audit-writer` reads the ack wait of the consumer the deployment made, at the start, and stops with an error that names both figures.
- **Deployments set an ack wait of 60 seconds,** twice the bound.

## Consequences

- A deployment knows the one figure to give its consumer, and a consumer made with a short ack wait stops the writer at its start rather than filling the log's transport with repeats.
- A switch of replicas costs at most the lease, the clock margin and 60 seconds of ack wait.
- The bound is a budget, not a timer: the writer does not cut a batch that runs past it. A batch that a slow seal host holds longer may see its messages delivered again; those it sealed are dropped as repeats by their ids, and the rest are sealed in a later batch.
- A change of the batch window or of what a batch does is a change of this bound, in a record of its own.

## Roads not taken

- **The batch window alone, 5 seconds, as the floor.** It is the least the bound can be, and it lets through an ack wait that a slow batch outlasts.
- **A deployment flag for the floor.** It moves a rule of the writer into each deployment, and a deployment could set it below what a batch takes.
