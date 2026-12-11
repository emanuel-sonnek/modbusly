---
status: accepted
---

# Write safety: read-only by default, never retried, outcomes classified

A write changes the state of a physical process, and a Modbus TCP client cannot always know whether a write took effect. Modbusly therefore opens every connection read-only and enforces the write mode in the backend, sends each write exactly once on an explicit user action, and reports one of five write outcomes (not sent, confirmed, rejected, accepted, unknown) instead of success or failure. Nothing re-sends a write automatically: not the frontend (`retry: 0`), not the client after a timeout, not a reconnect. Duplicate submissions carrying the same request identifier return the recorded outcome without sending again.

## Considered options

- **Writes always enabled, confirmation dialog only.** The dialog is a UI convention, not a server-side control; a stray script or a mis-click on a profile with many writable points could still write.
- **Automatic retry on timeout**, as the Implementation Guide's client model permits (§4.4.1.1). Re-sending a write whose first copy may already have been applied can apply it twice, which matters for command registers and Mask Write Register.
- **Read-only default, single send, classified outcome** (chosen).

## Consequences

- Users enable writes per connection; device profiles may request that writes start enabled, which the UI shows before connecting. (Superseded by [ADR 0005](0005-devices-hold-saved-reads.md): devices, which replaced device profiles, never request writes.)
- A change of an open connection's host, port or unit identifier returns its write mode to read-only, so that writes enabled for one server never apply to another without the user enabling them again; the change reconnects like a reconnect and sends nothing queued again.
- An unknown outcome is shown as such until the user resolves it with a read-back; see `docs/compliance.md` for how each exception code maps to a write outcome.
