---
status: accepted
---

# One outstanding transaction per connection

The Modbus TCP Implementation Guide allows a client to send several requests on one TCP connection without waiting (§4.2.1.1 rule 4, §4.4.1.2), but the number a server accepts is device-specific (`NumberMaxOfClientTransaction`, 1 to 16) and gateways to serial lines process one request at a time. Modbusly sends the next request on a connection only after the previous transaction has completed or timed out. This keeps timing measurements meaningful, makes a late response unambiguous (it carries a transaction identifier that is no longer pending and is discarded, §4.4.1.3), and lets the write outcome of every request be attributed to exactly one transaction.

## Considered options

- **Pipelining with a configurable window.** Higher throughput on capable servers, but failures and timeouts on busy or serial-backed devices become hard to explain to users, and a timed-out write blocks attribution of later responses.
- **Strictly serialized requests** (chosen). Polls and manual requests share one queue per connection.

## Consequences

- Throughput per connection is bounded by the round-trip time; users who need parallelism open a second connection.
- A configurable window can be added later behind an expert setting without changing the API.
