---
status: accepted
---

# Polls run in the browser, one read at a time

A poll repeats a read at an interval until the user stops it. The architecture planned a poll scheduler in the backend with an event stream to the browser. Modbusly instead runs each poll in the page that shows it: the page sends the same `POST …/read` as a manual read, waits for its answer, and only then schedules the next one on the next interval boundary, counting the boundaries it missed as skipped cycles. The poll ends with *Stop polling*, when the page leaves the connection or the tab closes, when the connection is lost, on an exception response or a request error, and after three failed reads in a row; it pauses while the tab is hidden. Intervals are 0.5 s to 60 s.

The decisive reason is cleanup: a poll that lives in the page cannot outlive it. When the tab closes, nothing is left in the backend that keeps sending requests to a device; at most the one read in flight is completed, never repeated. A backend poll would need a lease or heartbeat to notice a vanished page, and until it expired it would go on reading unseen. Polls also need no new endpoint and no long-lived HTTP connection: browsers allow six HTTP/1.1 connections per host, and an event stream per tab would use one up.

The load on a device stays bounded without a backend scheduler: one outstanding transaction per connection ([ADR 0002](0002-one-outstanding-transaction-per-connection.md)) applies to every request, a poll never has more than one read outstanding, and the shortest interval is 0.5 s. A backend minimum interval would protect nothing that the read endpoint, which any session can call, leaves open.

## Considered options

- **Backend scheduler with an event stream** (the original plan). Values arrive in every tab, and a skipped cycle is decided next to the transaction queue. But it needs leases for cleanup, a streaming endpoint whose write deadline must be lifted, reconnect handling of `EventSource`, and it keeps a connection per tab open.
- **Backend scheduler with a lease the page renews**. Cleanup within the lease time instead of at once; two endpoints and timer state per poll in the backend.
- **Polling in the page, one read at a time** (chosen).

## Consequences

- Every poll read is a normal read: it appears in the operation history (which then holds the last 200 reads, about 100 s at the shortest interval) and counts as session activity.
- Two tabs polling the same connection send two reads per interval; the backend serialises them.
- Values are shown only in the tab that polls. An event stream for live history and traffic remains planned separately.
- The frontend's polling does not use TanStack Query's `refetchInterval`, which cannot report skipped cycles or end a poll by the outcome of a read; `web/src/lib/poller.ts` schedules the cycles and is tested with fake timers.
