---
status: accepted
---

# Authenticate the local HTTP API even on loopback

The UI is bound to `127.0.0.1`, but loopback is shared by every user and process on the machine and is reachable from any web page in the user's browser, and the API can write to industrial devices. Every API request therefore requires a session: at startup Modbusly generates a random launch token and prints a URL containing it; opening that URL exchanges the token for an `HttpOnly`, `SameSite=Strict` session cookie. Host and Origin checks (against DNS rebinding and cross-site requests) are applied in addition, not instead.

## Considered options

- **Loopback binding plus Host/Origin checks only.** Stops web pages, not other local users or processes, and offers nothing once the UI is exposed.
- **User-chosen password.** Adds account management and a credential to store for a single-user desktop tool.
- **Launch token exchanged for a cookie** (chosen). One mechanism for local and exposed mode; the token lives only in memory and changes on every start.

## Consequences

- Opening `http://127.0.0.1:<port>/` without the token shows a page explaining where to find the startup URL; it does not reveal the token.
- Container users read the URL from the container log or set the token explicitly; see `docs/security.md`.
- Since Modbusly opens the browser itself (2026-12-11), the token travels to the browser in a start file only the user can read, never on a command line, and the file is deleted when Modbusly stops. After a crash the file can remain with a token that no longer works.
