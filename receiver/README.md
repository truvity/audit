# receiver

The Go module of `audit-receiver`, the service that every product reports to ([record 0052](../docs/decisions/0052-audit-receiver-the-service-every-product-reports-to.md)).

**An internal start, with nothing to install.** `internal/receiverd` holds the start-up settings, the reviewed list of callers, the reading of the action table and the refusals at a start. There is no program, nothing listens and nothing is sent. [The plan](../docs/plan.md#planned-by-records-0051-to-0054) says what else is planned.
