# HTTP API

**Status: implemented in part (developer preview).** The API under `/api/v1` lets the bundled web interface open connections, read and write the four data tables with the standard function codes, inspect write outcomes, read the device identification, inspect each connection's operation history with its frames, manage devices and list the session's recent connections. It is used only by the web interface that the same binary serves; it is not a public API and may change between versions. Planned endpoints are listed at the end. Code: `internal/httpapi` (handlers), `internal/session` (application layer), `internal/access` (access controls).

Related documents: [security design](security.md), [architecture](architecture.md), [compliance matrix](compliance.md), [ADR 0001](adr/0001-authenticate-local-api.md) (authentication), [ADR 0003](adr/0003-write-safety-model.md) (write safety).

## Access

Every request passes these checks, in this order ([security design](security.md#browser-facing-protections)):

1. **Host.** The `Host` header must be `127.0.0.1:<port>`, `localhost:<port>`, `[::1]:<port>`, an address the server was bound to with `--allow-remote`, or a name given with `--allowed-host`. Otherwise: `421`, code `host_not_allowed`. This applies to the web interface and `/session` too.
2. **Origin** (`/api/` only). A present `Origin` header must name an allowed origin (`http://` or `https://` with an allowed host); `POST`, `PATCH`, `DELETE` and every other method except `GET` and `HEAD` must carry one. A present `Sec-Fetch-Site` header must be `same-origin`. Otherwise: `403`, code `origin_not_allowed`, `origin_required` or `cross_site_request`. No response carries `Access-Control-*` headers, so cross-origin preflights fail.
3. **Session** (`/api/` only). The cookie `modbusly_session` must name a live session. Otherwise: `401`, code `session_required`.

### Starting a session

At startup Modbusly prints a launch URL:

```text
http://127.0.0.1:7502/session?token=<43 characters>
```

`GET /session?token=…` compares the token with the launch token in constant time. If it matches, a new session starts, the response sets the cookie and redirects to `/` with `303 See Other`, so the token leaves the address bar:

```http
Set-Cookie: modbusly_session=<random>; Path=/; HttpOnly; SameSite=Strict
Location: /
Cache-Control: no-store
```

The cookie is `Secure` when the request arrived over TLS. A missing or wrong token gets `403`, code `invalid_token`, and no cookie. Each exchange starts a new session; the token stays valid until the process ends, so several browsers can use it.

### Session lifetime

- A session ends after 12 hours without a request, when it is ended with `DELETE /api/v1/session`, when the session limit forces it out, and when the process stops. Sessions live in memory only.
- When a session ends, all its connections are closed and their write journals and histories discarded.
- Each session sees only its own connections. Several tabs of one browser share the cookie and therefore the session.

## Conventions

- Request bodies are JSON: `Content-Type: application/json` (a `charset` parameter is allowed), at most 64 KiB, exactly one JSON object, no unknown fields. Field names are camelCase.
- Every `/api/` response carries `Cache-Control: no-store` and the security headers of the [security design](security.md).
- Timestamps are RFC 3339 in UTC with milliseconds, for example `2026-10-28T12:00:00.123Z`.
- Connection and device IDs are 32 hexadecimal digits (128 random bits).
- Addresses are zero-based PDU addresses 0–65535 (APP §4.4): the register a manual calls 40001 has address 0.
- Raw frames (ADUs, MBAP header included) are lower-case hexadecimal strings.

## Errors

Requests that the API refuses get an RFC 9457 problem response, `Content-Type: application/problem+json`:

```json
{
  "type": "about:blank",
  "title": "Bad Request",
  "status": 400,
  "code": "invalid_field",
  "detail": "must be 0 to 65535",
  "field": "address"
}
```

`code` is stable and machine-readable; `detail` is for people and may change; `field` names the request field when the problem concerns one.

| Status | Code                                                          | Meaning                                                                                                                                                                                                                                                                                                                |
| ------ | ------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 400    | `invalid_json`                                                | The body is not exactly one valid JSON object.                                                                                                                                                                                                                                                                         |
| 400    | `unknown_field`                                               | The body has a field the endpoint does not accept (`field` names it).                                                                                                                                                                                                                                                  |
| 400    | `missing_field`                                               | A required field is missing.                                                                                                                                                                                                                                                                                           |
| 400    | `invalid_field`                                               | A field has the wrong type or an invalid value, including Modbus limits (quantity, range beyond address 65535, values per function code). Nothing was sent.                                                                                                                                                            |
| 401    | `session_required`                                            | No valid session.                                                                                                                                                                                                                                                                                                      |
| 403    | `invalid_token`                                               | `/session` with a missing or wrong launch token.                                                                                                                                                                                                                                                                       |
| 403    | `origin_not_allowed`, `origin_required`, `cross_site_request` | The Origin checks failed.                                                                                                                                                                                                                                                                                              |
| 404    | `not_found`                                                   | No such endpoint under `/api/`.                                                                                                                                                                                                                                                                                        |
| 404    | `connection_not_found`                                        | No connection with this ID in this session; a connection of another session gives the same answer.                                                                                                                                                                                                                     |
| 404    | `history_entry_not_found`                                     | The connection's history has no entry with this ID: it never existed, was dropped as the history filled up, or was cleared.                                                                                                                                                                                            |
| 404    | `device_not_found`                                            | No device with this ID.                                                                                                                                                                                                                                                                                                |
| 405    | `method_not_allowed`                                          | The endpoint does not accept the method; the `Allow` header lists those it does.                                                                                                                                                                                                                                       |
| 409    | `connection_limit`                                            | The session already has the maximum number of connections.                                                                                                                                                                                                                                                             |
| 409    | `write_mode_read_only`                                        | Writes are not enabled on the connection. Nothing was sent.                                                                                                                                                                                                                                                            |
| 409    | `request_id_reused`                                           | The `requestId` was used for a different write on this connection. Nothing was sent.                                                                                                                                                                                                                                   |
| 409    | `write_in_progress`                                           | A write with this `requestId` is still running. Nothing was sent.                                                                                                                                                                                                                                                      |
| 409    | `device_name_taken`                                           | Another device has this name, compared without regard to case (`field` is `name`). Nothing was saved.                                                                                                                                                                                                                  |
| 409    | `device_limit`                                                | There are 100 devices already. Nothing was saved.                                                                                                                                                                                                                                                                      |
| 413    | `body_too_large`                                              | The body exceeds 64 KiB.                                                                                                                                                                                                                                                                                               |
| 415    | `unsupported_media_type`                                      | The body is not `application/json`.                                                                                                                                                                                                                                                                                    |
| 421    | `host_not_allowed`                                            | The `Host` header is not allowed.                                                                                                                                                                                                                                                                                      |
| 500    | `internal_error`                                              | An unexpected error; details are only in the server log.                                                                                                                                                                                                                                                               |
| 503    | `shutting_down`                                               | The server is stopping.                                                                                                                                                                                                                                                                                                |
| 503    | `devices_unavailable`                                         | Devices cannot be used: there is no configuration directory, or the device file cannot be read or written, is invalid, or has a newer schema version. `detail` gives the reason and the file's path. Nothing was changed; the file is never overwritten ([devices](devices.md#a-file-modbusly-cannot-use)).            |

### Modbus errors

Once a read or write has been handed to the Modbus client, the answer is `200` whatever the device did, because the transaction itself is the diagnostic result. Its `error` field is `null` on success, otherwise:

```json
{
  "code": "exception",
  "message": "modbus transaction 0x0003 (sent): modbus exception 0x02 (Illegal Data Address) for function code 0x03",
  "sent": true,
  "exceptionCode": 2,
  "exceptionName": "Illegal Data Address"
}
```

| `code`            | Meaning                                                                                                             |
| ----------------- | ------------------------------------------------------------------------------------------------------------------- |
| `exception`       | The server answered with an exception response; `exceptionCode` and `exceptionName` (APP §7) say which.             |
| `protocol_error`  | The response violates the specification; `spec` cites the rule. The connection stays open unless the framing broke. |
| `timeout`         | No response within the response timeout.                                                                            |
| `not_connected`   | The connection is not connected; nothing was sent. Reconnect first.                                                 |
| `connection_lost` | The connection ended while the request was outstanding.                                                             |
| `closed`          | The connection was closed by the user or by the end of the session while the request was outstanding.               |
| `cancelled`       | The HTTP request ended (for example, the tab was closed) before the response arrived.                               |
| `transport_error` | Any other failure of the transaction.                                                                               |

`sent` tells whether the request may have reached the device. For writes, the `outcome` field classifies this further.

History entries of connection events ([history](#get-apiv1connectionsidhistory)) use the same shape, with these codes: `connect_failed` (the TCP connection could not be established), `connect_timeout` (not within the connect timeout), `closed` and `cancelled` (the attempt was ended), and `connection_lost` (the connection ended without being closed here; `message` gives the cause). Nothing is sent in any of them.

## Limits

| Limit                                | Value                                                                                                                      |
| ------------------------------------ | -------------------------------------------------------------------------------------------------------------------------- |
| Request body                         | 64 KiB                                                                                                                     |
| Sessions at once                     | 8; a new session ends the least recently used one                                                                          |
| Session idle timeout                 | 12 hours                                                                                                                   |
| Connections per session              | 16                                                                                                                         |
| Write journal entries per connection | 1000; the oldest entry is dropped first, and with it the record of its `requestId`                                         |
| History entries per connection       | 200; the oldest entry is dropped first and counted in `dropped`                                                            |
| Transactions per history entry       | 4, the last ones of the operation; earlier ones are counted in `omittedTransactions`                                       |
| Device identification access         | 80 s in all, whatever the number of transactions of the stream; each transaction also has its response timeout             |
| `requestId`                          | 1–64 characters: letters, digits, `-`, `_`                                                                                 |
| Read quantity per request            | 1–2000 coils or discrete inputs, 1–125 registers (APP §6.1–§6.4); larger ranges are not split yet                          |
| Write quantity per request           | 1 for 0x05 and 0x06, 1–1968 coils for 0x0F, 1–123 registers for 0x10 (APP §6.5, §6.6, §6.11, §6.12)                        |
| Connect and response timeout         | 100 ms – 60 s each; defaults 3 s and 2 s                                                                                   |
| Connection name                      | 0–64 characters, no control or formatting characters                                                                       |
| Recent connections per session       | 10, newest first; kept in memory only                                                                                      |
| Devices                              | 100 on this machine, each with at most 256 saved reads; names and labels of 1–64 characters ([devices](devices.md#limits)) |

`GET /api/v1/status` reports the limits that apply.

## Endpoints

### `GET /api/v1/status`

```json
{
  "version": "dev",
  "exposed": false,
  "session": {
    "expiresAt": "2026-10-29T00:00:00.000Z",
    "idleTimeoutSeconds": 43200
  },
  "limits": {
    "maxConnections": 16,
    "journalSize": 1000,
    "historySize": 200,
    "maxBodyBytes": 65536,
    "maxRequestIdLength": 64,
    "recentConnections": 10,
    "maxDevices": 100,
    "maxReads": 256
  }
}
```

`exposed` is true when the server listens on a non-loopback address (`--allow-remote`); the web interface shows a permanent warning then.

### `DELETE /api/v1/session`

Ends the session: its connections are closed and the cookie is removed. `204 No Content`.

### `GET /api/v1/connections`

The session's connections, oldest first: `{ "connections": [ <connection>, … ] }`.

### `POST /api/v1/connections`

Creates a connection and connects it. Connecting sends nothing but the TCP handshake: Modbus has no handshake of its own, and Modbusly never probes a device on its own.

| Field               | Required | Value                                                                                                                                                                                                                                                                                                            |
| ------------------- | -------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `name`              | no       | A name for the connection, shown instead of `host:port`: at most 64 characters without control or formatting characters; surrounding white space is removed. Empty or missing: none                                                                                                                              |
| `deviceId`          | no       | The saved device the settings come from; it must exist (`invalid_field` otherwise, `503 devices_unavailable` when devices cannot be read). A reference only: the settings are those of this request, and changing or deleting the device later does not change the connection                                    |
| `host`              | yes      | IP address or host name of the server or gateway                                                                                                                                                                                                                                                                 |
| `port`              | no       | 1–65535; default 502                                                                                                                                                                                                                                                                                             |
| `unitId`            | yes      | 0–255. No default: 255 (0xFF) is recommended for a device addressed directly by IP, 1–247 for a device behind a gateway (TCP §4.4.1.2); 0 is broadcast on gateways                                                                                                                                               |
| `connectTimeoutMs`  | no       | 0 (default 3000) or 100–60000                                                                                                                                                                                                                                                                                    |
| `responseTimeoutMs` | no       | 0 (default 2000) or 100–60000                                                                                                                                                                                                                                                                                    |
| `writeMode`         | no       | `"readOnly"` (default) or `"enabled"`                                                                                                                                                                                                                                                                            |

`201 Created` with `Location: /api/v1/connections/{id}` and the connection. A failed connection attempt still creates the connection, with `state` `"disconnected"` and the cause in `lastError`, so that it can be reconnected.

A connection:

```json
{
  "id": "4f0c2a8e6b1d4f6e9a3b5c7d9e1f2a3b",
  "name": null,
  "deviceId": null,
  "host": "192.0.2.10",
  "port": 502,
  "unitId": 1,
  "connectTimeoutMs": 3000,
  "responseTimeoutMs": 2000,
  "reads": [],
  "writeMode": "readOnly",
  "trace": false,
  "state": "connected",
  "responding": false,
  "lastError": null,
  "discardedResponses": 0,
  "createdAt": "2026-10-28T12:00:00.000Z"
}
```

`name` and `deviceId` are `null` when the connection has none. `reads` are the connection's own saved reads, each `{ "label", "table", "address", "quantity" }` as in a device: kept by Modbusly in memory only, until they are saved in a device or the connection ends. A connection that reaches `connected`, when opened or reconnected, becomes the newest of the session's [recent connections](#get-apiv1recent-connections). `trace` tells whether protocol tracing is on ([history](#get-apiv1connectionsidhistory)); it starts off. `state` is `disconnected`, `connecting`, `connected` or `lost` (with the cause in `lastError`). `responding` becomes true with the first valid Modbus response on the current TCP connection, an exception response included. `discardedResponses` counts responses that matched no outstanding request, such as late answers after a timeout (TCP §4.4.1.3).

### `GET /api/v1/connections/{id}`

The connection.

### `PATCH /api/v1/connections/{id}`

Changes the write mode, protocol tracing, the device reference, the connection settings, or several of them: `{ "writeMode": "enabled" }`, `{ "writeMode": "readOnly" }`, `{ "trace": true }`, `{ "trace": false }`, `{ "deviceId": "<device ID>" }` or `{ "deviceId": null }`, `{ "reads": [ … ] }` (the connection's own saved reads, the whole new list, with the rules of a device's `reads`; checked before anything changes, kept in memory only), and the settings `name`, `host`, `port`, `unitId`, `connectTimeoutMs` and `responseTimeoutMs` with the rules of `POST` (a missing one keeps its value, an empty name removes the name, a timeout of 0 takes the default); at least one field is required (`missing_field` names `writeMode` otherwise). A change of the settings keeps the connection's ID, journal and history. If only the name changes, nothing else happens. Otherwise the TCP connection is closed and opened again with the new settings, as `reconnect` does: requests queued or outstanding on the old connection end and are never sent again, a write among them has the outcome `unknown`, and the history gets a `settingsChanged` entry. If host, port or unit identifier change, the write mode returns to `readOnly` (ADR 0003); therefore `writeMode` cannot be part of the same request (`invalid_field`). A failed attempt still answers `200` with the connection `disconnected` and its `lastError`. `deviceId` must name an existing device (`invalid_field` otherwise, `503 devices_unavailable` when devices cannot be read) or be `null` for none; like the reference given when opening, it is for display only and changes no setting. Every field is checked before anything changes. Writes already running are not affected. No change sends anything to the device. Returns the connection.

### `DELETE /api/v1/connections/{id}`

Closes the connection and discards its journal and history. A request outstanding at that moment ends with `closed`; a write among them has the outcome `unknown`. `204 No Content`.

### `POST /api/v1/connections/{id}/reconnect`

Closes the TCP connection, if any, and connects again. Requests that were queued or outstanding on the old connection are never sent again (ADR 0003). Returns the connection.

### `POST /api/v1/connections/{id}/read`

```json
{ "functionCode": 3, "address": 4, "quantity": 2 }
```

`functionCode` is 1 (coils), 2 (discrete inputs), 3 (holding registers) or 4 (input registers); all fields are required. Response, `200`:

```json
{
  "functionCode": 3,
  "address": 4,
  "quantity": 2,
  "registers": [1000, 65535],
  "text": {
    "highByteFirst": { "registers": ["··", "··"], "combined": "····" },
    "lowByteFirst": { "registers": ["··", "··"], "combined": "····" }
  },
  "error": null,
  "transaction": {
    "sent": true,
    "transactionId": 7,
    "unitId": 1,
    "request": "000700000006010300040002",
    "response": "00070000000701030403e8ffff",
    "sentAt": "2026-10-28T12:00:01.000Z",
    "receivedAt": "2026-10-28T12:00:01.004Z",
    "roundTripMicros": 4210,
    "responseFunctionCode": 3
  },
  "deviations": [],
  "historyId": 2
}
```

`historyId` is the read's entry in the connection's [history](#get-apiv1connectionsidhistory). Function codes 1 and 2 return `bits` (`true` = ON) instead of `registers`. Values are raw: registers are 16-bit unsigned integers, never combined into larger types. On an error, neither `bits` nor `registers` is present. `deviations` lists departures from the specification that still allowed decoding, each with `field`, `detail` and `spec`. Fields of `transaction` that did not happen are `null`. `roundTripMicros` has the resolution of the operating system's monotonic clock; where that clock is coarse (Windows), a very fast response can show `0`.

Function codes 3 and 4 also return the registers read as ASCII text, in both byte orders, so that the page can switch between them without another read:

```json
"text": {
  "highByteFirst": { "registers": ["DA", "00", "1-", "Na", "me", "··"], "combined": "DA001-Name" },
  "lowByteFirst": { "registers": ["AD", "00", "-1", "aN", "em", "··"], "combined": "AD00-1aNem" }
}
```

`highByteFirst` takes each register's high byte first, the order in which it is sent (APP §4.2); `lowByteFirst` swaps the two bytes, as some devices store text. `registers` holds two characters per register; `combined` is the text of the whole range without its trailing 0x00 bytes (padding), so it may be empty. Every byte outside printable ASCII (0x20–0x7E), 0x00 included, is `·` (U+00B7), in both. Text is an interpretation, not part of the specification; `text` is absent for bits and on an error.

### `POST /api/v1/connections/{id}/write`

```json
{
  "requestId": "8a6e1c9e-77d2-4c1b-9a51-0f3b2f1d6a4e",
  "functionCode": 16,
  "address": 10,
  "registers": [0, 65535]
}
```

| Field          | Value                                                                                                        |
| -------------- | ------------------------------------------------------------------------------------------------------------ |
| `requestId`    | Required. Generated by the client for each user action; 1–64 letters, digits, `-`, `_`                       |
| `functionCode` | 5 (Write Single Coil), 6 (Write Single Register), 15 (Write Multiple Coils) or 16 (Write Multiple Registers) |
| `address`      | Starting address                                                                                             |
| `coils`        | For 5 and 15: booleans, `true` = ON (sent as 0xFF00 / bit 1)                                                 |
| `registers`    | For 6 and 16: integers 0–65535                                                                               |

Function codes 5 and 6 take exactly one value. A write is sent at most once, and only while the connection's write mode is `enabled`; otherwise the answer is `409 write_mode_read_only` and nothing is sent. Response, `200`:

```json
{
  "requestId": "8a6e1c9e-77d2-4c1b-9a51-0f3b2f1d6a4e",
  "functionCode": 16,
  "address": 10,
  "registers": [0, 65535],
  "at": "2026-10-28T12:00:02.000Z",
  "outcome": "confirmed",
  "replayed": false,
  "error": null,
  "transaction": { "sent": true, "transactionId": 8, "…": "as for reads" },
  "deviations": [],
  "historyId": 3
}
```

`outcome` is one of the five write outcomes ([compliance §7](compliance.md#7-exception-codes-app-7)):

| `outcome`   | Meaning                                                                                                                                                                                                                                                                                  |
| ----------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `confirmed` | The server acknowledged the write with a correct echo.                                                                                                                                                                                                                                   |
| `notSent`   | Nothing was sent: not connected, or the HTTP request ended while the write waited for its turn. The device cannot have changed.                                                                                                                                                          |
| `rejected`  | Exception 01, 02, 03, 06 or 0A: the write was not performed.                                                                                                                                                                                                                             |
| `accepted`  | Exception 05 _Acknowledge_: accepted, completion not confirmed.                                                                                                                                                                                                                          |
| `unknown`   | The request may have reached the device, but nothing says whether it was applied: timeout, connection lost or closed after sending, malformed acknowledgement, or exception 04, 08, 0B or an undefined code. Only a read-back shows the device's state; do not repeat the write blindly. |

**Duplicate submissions** (ADR 0003): a `requestId` already used for the same write on this connection returns the recorded result with `"replayed": true` and sends nothing, also if the connection has become read-only since. The same `requestId` with different content is refused with `409 request_id_reused`; while the first write still runs, a duplicate gets `409 write_in_progress`. The record of a `requestId` ends when its entry leaves the journal (1000 entries), so clients must generate a new identifier for every user action, for example a UUID.

### `GET /api/v1/connections/{id}/journal`

The connection's write journal, oldest first: `{ "entries": [ <write result>, … ] }`. Each attempt that reached the Modbus client is an entry, whatever its outcome; refusals before that (invalid input, read-only, duplicate) are not, and replays do not add entries. Every attempt is also written to the server log with target, values (the first 16) and outcome.

### `POST /api/v1/connections/{id}/device-identification`

Read Device Identification, function code 0x2B with MEI type 0x0E (APP §6.21). It is a read: it needs no write mode.

| Field              | Value                                                                                                                                                                 |
| ------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `readDeviceIdCode` | Required. 1 basic (objects 0x00–0x02), 2 regular (adds 0x03–0x7F), 3 extended (adds 0x80–0xFF), all by stream access from object 0; 4 one object by individual access |
| `objectId`         | For code 4 only, required there: 0–255. A stream access always starts at object 0, so the field is refused for codes 1–3                                              |

A stream continues with further requests while the device says _More Follows_; each is part of the one access, not a retry, and an object ID asked for twice ends the stream with a protocol error, so a stream has at most 256 transactions. The whole access is bounded to 80 s. Response, `200`:

```json
{
  "readDeviceIdCode": 1,
  "objectId": null,
  "conformity": { "level": 129, "category": "basic", "individualAccess": true },
  "objects": [
    {
      "id": 0,
      "name": "VendorName",
      "category": "basic",
      "hex": "41636d65",
      "text": "Acme"
    },
    {
      "id": 2,
      "name": "MajorMinorRevision",
      "category": "basic",
      "hex": "0102",
      "text": null
    }
  ],
  "error": null,
  "transactions": [{ "sent": true, "transactionId": 9, "…": "as for reads" }],
  "deviations": [],
  "historyId": 4
}
```

`conformity` is the level the device reported (APP §6.21: 0x01–0x03, 0x81–0x83 with individual access); a device asked for more than it supports answers at its own level. Each object's `name` is the APP name, `reserved` or `private`; `hex` is its value as sent, and `text` the same value as a string only if every byte is printable ASCII (0x20–0x7E), otherwise `null`. On an error, `conformity` and `objects` are `null`: a device without device identification answers exception 01, an unknown object of an individual access exception 02. `transactions` lists every transaction of the access, `deviations` those of all of them.

### `GET /api/v1/connections/{id}/history`

The connection's operation history, oldest first: every read, write and device identification that reached the Modbus client, every connection attempt and reconnect, and every loss of the connection. Refusals before sending (invalid input, read-only, duplicate `requestId`) and replays are not operations. Listing sends nothing to the device.

```json
{
  "trace": false,
  "size": 200,
  "dropped": 0,
  "entries": [
    {
      "id": 2,
      "kind": "read",
      "at": "2026-10-28T12:00:01.000Z",
      "durationMicros": 4500,
      "functionCode": 3,
      "functionName": "Read Holding Registers",
      "address": 4,
      "quantity": 2,
      "readDeviceIdCode": null,
      "objectId": null,
      "outcome": null,
      "error": null,
      "traced": false,
      "omittedTransactions": 0,
      "settingsChange": null,
      "transactions": [
        {
          "sent": true,
          "transactionId": 7,
          "unitId": 1,
          "sentAt": "2026-10-28T12:00:01.000Z",
          "receivedAt": "2026-10-28T12:00:01.004Z",
          "roundTripMicros": 4210,
          "request": null,
          "response": null,
          "deviations": []
        }
      ]
    }
  ]
}
```

| Field                                 | Meaning                                                                                                                                                                                   |
| ------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `id`                                  | Numbers the connection's entries from 1; never reused, also not after the history was cleared                                                                                             |
| `kind`                                | `read`, `write`, `deviceIdentification`, `connect` (the attempt when the connection was opened), `reconnect`, `connectionLost`, `settingsChanged` (the attempt with new settings)         |
| `at`, `durationMicros`                | When the operation started, and how long it took from waiting for its turn on the connection to its end                                                                                   |
| `functionCode`, `functionName`        | For reads, writes and device identification                                                                                                                                               |
| `address`, `quantity`                 | For reads and writes: the start and the number of items read or written. Written values are never part of the entry, only of its frames                                                   |
| `readDeviceIdCode`, `objectId`        | For device identification; `objectId` for code 4 only                                                                                                                                     |
| `outcome`                             | For writes: the write outcome                                                                                                                                                             |
| `error`                               | As for reads ([Modbus errors](#modbus-errors)), or a connection event code                                                                                                                |
| `traced`                              | Protocol tracing was on when the entry was recorded, so its transactions have frames                                                                                                      |
| `transactions`, `omittedTransactions` | The last 4 transactions of the operation with their timing and deviations; earlier ones of a long device identification stream are counted only. Connection events have none              |
| `settingsChange`                      | For `settingsChanged`: `from` and `to`, each `{ "host", "port", "unitId" }`, and `writeModeReset`, true if writes were enabled and the write mode returned to read-only; `null` otherwise |

`trace` reports whether protocol tracing is on, `size` the number of entries kept, `dropped` how many were dropped since the history was last cleared. The list never carries frames (`request` and `response` are `null`), because the web interface refreshes it every 2 seconds; one entry has them.

**Protocol tracing** (`PATCH /api/v1/connections/{id}` with `"trace"`) is off for every new connection. Only while it is on does the history keep the request and response ADUs of each transaction, written values included. Switching it off keeps the frames already recorded until their entries are dropped or cleared. The history lives in memory only, is never written to the log, and is discarded with the connection.

### `GET /api/v1/connections/{id}/history/{entry}`

One entry as in the list, with its frames: `request` and `response` are the ADUs as lower-case hexadecimal (or `null` if not recorded, not sent or not received), and `requestFields` and `responseFields` annotate them field by field (omitted when there is no frame):

```json
{
  "offset": 8,
  "length": 2,
  "name": "Starting address",
  "value": "4 (0x0004)",
  "spec": "APP §6.3",
  "problem": null
}
```

The fields cover the frame from its first to its last byte without gaps: the MBAP header (TCP §3.1.3), the function code, and the fields of 0x01–0x06, 0x0F, 0x10, 0x2B / 0x0E and exception responses (APP §6, §7). The response is compared with its request: transaction and unit identifier, function code, byte count, echoed fields, conformity level and More Follows. `problem` says, in English, how a field breaks a rule or departs from the request, for example a truncated field, bytes after the last field or a unit identifier that was not copied. Other function codes are shown as data that is not interpreted. Annotation describes what was on the wire; whether the client accepted the response is in the entry's `error`.

### `DELETE /api/v1/connections/{id}/history`

Removes every entry; entry IDs continue where they were. `204 No Content`.

### `GET /api/v1/recent-connections`

The settings of the session's last 10 connections that reached `connected`, newest first. One entry per host, port and unit identifier, with the latest name and timeouts. They are kept in memory only and end with the session; Modbusly never writes them to disk. No write mode is kept: a connection opened from them starts read-only.

```json
{
  "recent": [
    {
      "name": "Boiler room meter",
      "deviceId": null,
      "host": "192.0.2.10",
      "port": 502,
      "unitId": 1,
      "connectTimeoutMs": 3000,
      "responseTimeoutMs": 2000,
      "usedAt": "2026-10-29T12:00:00.000Z"
    }
  ]
}
```

### `DELETE /api/v1/recent-connections`

Forgets the session's recent connections; open connections are not affected. `204 No Content`.

### Devices

Devices belong to the machine, not to a session: every session sees the same devices. They are stored in one file ([devices](devices.md), with the file format and its location); nothing here sends anything to a server.

#### `GET /api/v1/devices`

Every device, ordered by name, and the device file they are kept in: `{ "devices": [ <device>, … ], "file": "/home/user/.config/modbusly/devices.json" }`. `file` is the absolute path of `devices.json` on the computer that runs Modbusly (in the container image, the path inside the container), so that the interface can show where devices are stored, for example for backups. It is only reported: no request sets or changes it; the directory comes from `--config-dir`, `MODBUSLY_CONFIG_DIR` or the operating system ([devices](devices.md#where-the-file-is)). It is also there before the first device is saved, when the file does not exist yet. A device:

```json
{
  "id": "9b1c4e7a2d5f8e3b6a9c1d4e7f2a5b8c",
  "name": "Boiler room meter",
  "host": "192.0.2.10",
  "port": 502,
  "unitId": 1,
  "connectTimeoutMs": 3000,
  "responseTimeoutMs": 2000,
  "reads": [
    { "label": "Device name", "table": "holdingRegisters", "address": 52, "quantity": 10 },
    { "label": "Voltages", "table": "inputRegisters", "address": 0, "quantity": 6 }
  ],
  "createdAt": "2026-10-29T12:00:00.000Z",
  "updatedAt": "2026-10-29T12:00:00.000Z"
}
```

#### `POST /api/v1/devices`

Saves a new device. The body is a device without `id`, `createdAt` and `updatedAt`:

| Field                                   | Required | Value                                                                                                                                                                                                                                                                                                                                                                                                                           |
| --------------------------------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `name`                                  | yes      | 1–64 characters, no control or formatting characters; surrounding white space is removed; unique without regard to case (`409 device_name_taken`)                                                                                                                                                                                                                                                                               |
| `host`                                  | yes      | IP address (IPv6 without brackets) or host name, as for a connection                                                                                                                                                                                                                                                                                                                                                            |
| `port`                                  | no       | 1–65535; default 502                                                                                                                                                                                                                                                                                                                                                                                                            |
| `unitId`                                | yes      | 0–255                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `connectTimeoutMs`, `responseTimeoutMs` | no       | 100–60000; defaults 3000 and 2000                                                                                                                                                                                                                                                                                                                                                                                               |
| `reads`                                 | no       | At most 256 saved reads `{ "label", "table", "address", "quantity" }`, all four required: `label` follows the rules of `name` and is unique within the device without regard to case; `table` is `coils`, `discreteInputs`, `inputRegisters` or `holdingRegisters`; `address` 0–65535 (APP §4.4); `quantity` 1–2000 for coils and discrete inputs, 1–125 for registers (APP §6.1–§6.4), with `address + quantity` at most 65536 |

Problems name the field as a path, for example `"field": "reads[3].quantity"`. There is no field for a write mode: a device cannot enable writes, and a saved read only reads. `201 Created` with `Location: /api/v1/devices/{id}` and the device.

#### `GET /api/v1/devices/{id}`

The device, or `404 device_not_found`.

#### `PUT /api/v1/devices/{id}`

Replaces the device's name, settings and saved reads with the body (the same fields as `POST`, defaults included); `createdAt` stays, `updatedAt` changes. Open connections keep the settings they were opened with. Returns the device.

#### `DELETE /api/v1/devices/{id}`

Deletes the device. Open connections that refer to it stay as they are. `204 No Content`.

## Planned

- Larger read ranges split into several requests, and value decoding (data types, word order, scaling).
- Mask Write Register, Read/Write Multiple Registers, file records, FIFO queue and raw requests.
- The event stream (`GET /api/v1/connections/{id}/events`), which would carry history entries live. Polls run in the browser as repeated reads through `POST …/read` ([ADR 0004](adr/0004-polls-run-in-the-browser.md)); the API has no poll endpoint. History export, statistics and late or unmatched responses as entries (they are counted in `discardedResponses`): planned with the traffic log. Scans are planned.
- Import and export of devices.
