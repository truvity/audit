# receiver

The Go module of `audit-receiver`, the service that every product reports to ([record 0052](../docs/decisions/0052-audit-receiver-the-service-every-product-reports-to.md)).

**An internal start, with nothing to install.** `internal/receiverd` holds the start-up settings, the reviewed list of callers, the reading of the action table and the refusals at a start. `internal/queue` holds the connection to the queue, which is tried again for ever, and the sending of a message again with the same id. There is no program and nothing listens. [The plan](../docs/plan.md#planned-by-records-0051-to-0055) says what else is planned.
