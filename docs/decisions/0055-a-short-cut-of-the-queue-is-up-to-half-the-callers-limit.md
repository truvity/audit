# 0055. A short cut of the queue is up to half the caller's time limit

Status: accepted, 2027-01-02 (the owner's decision, 2027-01-02). It partly supersedes [0052](0052-audit-receiver-the-service-every-product-reports-to.md): which cut of the queue fails no call.

## Context

- **[0052](0052-audit-receiver-the-service-every-product-reports-to.md) says that a cut of the queue "shorter than the caller's time limit fails no call".** REQ-AUDIT-398 says the same.
- **No receiver can keep that to the last moment.** When the queue is back, the receiver must connect, log in and send the message again before the caller's limit ends. In a first experiment with one NATS server on one machine and no TLS, calls went through 0.30 to 0.37 seconds after the start of a cut of 300 ms. TLS and a network between two machines need more.
- **A promise that no test can hold is not a promise.** A test needs a length of the cut that a right receiver always passes.

## Decision

- **A cut of up to half the caller's time limit fails no call.** With the defaults of [0052](0052-audit-receiver-the-service-every-product-reports-to.md#what-the-product-holds) that is 2.5 seconds for a stored row and 1 second for a required call, whose two tries share its 2 seconds.
- **The same holds for a login to the queue that ends and is renewed.**
- **After a longer cut a call may still succeed,** and nothing promises it. A call that fails gets "no answer" (`unavailable`, reason `upstream`, or `deadline_exceeded`), and the product does what [0052](0052-audit-receiver-the-service-every-product-reports-to.md#what-the-product-holds) says: a stored row goes out again with the same id.
- **The limits of the products do not change.** The receiver still keeps trying to reach the queue for ever.
- **The measurement in a cluster** ([0052](0052-audit-receiver-the-service-every-product-reports-to.md#build-order), step 6) checks the number.

REQ-AUDIT-413 replaces REQ-AUDIT-398.

## Consequences

- The promise is a little smaller than the words of 0052, and it can be tested.
- A required call, such as a sign-in, may fail in a cut of more than 1 second. With the words of 0052 a product could have counted on almost 2.

## Roads not taken

- **Keep the promise up to the whole limit and give products longer limits.** It matches the words of 0052. But a person who signs in then waits longer in every cut.
- **A fixed time in place of a share, such as 1 second.** Simple to read. But a product may set its own limit, and a best-effort call has only half a second.
