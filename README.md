# Modbusly

A cross-platform graphical Modbus TCP client and diagnostic tool.

## Quick start

Modbusly is one program with nothing else to install. It runs on your computer and you use it in your web browser.

1. **Install it with a package manager.** It is installed with one command, kept up to date by the package manager, and starts without the security warnings that Windows and macOS show for a program downloaded with a browser:
   - macOS and Linux, with [Homebrew](https://brew.sh): `brew install emanuel-sonnek/tap/modbusly`
   - Windows, with [Scoop](https://scoop.sh): `scoop bucket add modbusly https://github.com/emanuel-sonnek/scoop-bucket`, then `scoop install modbusly`

   Without a package manager, download the archive for your computer from the [releases page](https://github.com/emanuel-sonnek/modbusly/releases) and extract it ([installation](docs/installation.md#download)). Windows and macOS then warn on the first start, because Modbusly is not code-signed ([unsigned binaries](docs/installation.md#unsigned-binaries)): on Windows choose _More info_ and _Run anyway_; on macOS run `xattr -d com.apple.quarantine modbusly` in the extracted folder once.
2. **Start Modbusly:** run `modbusly` in a terminal, or on Windows choose _Modbusly_ in the Start menu (Scoop) or double-click `modbusly.exe` (archive).
3. **Your browser opens Modbusly.** If it does not, open the address shown in Modbusly's window (`http://127.0.0.1:7502/session?token=…`) in a browser on the same computer.
4. **Connect to a device:** enter its IP address, press _Connect_, choose what to read and press _Read_. Nothing is ever written to a device until you turn writes on for that connection.

To stop Modbusly, close its window or press `Ctrl+C` in it. Modbusly is reachable only from this computer. If port 7502 is taken by another program, it uses the next free port by itself. More: [installation](docs/installation.md), including the [container image](docs/installation.md#container-image) for servers, and [using the web interface](#using-the-web-interface-developer-preview).

## Status

Developer preview, released for Linux, Windows and macOS from version 0.1.0 on (see [download and installation](#download-and-installation)). **The web interface connects to Modbus TCP devices, reads their data once or by polling, writes coils and holding registers after an explicit review, shows what happened on the wire in a separate diagnostics view, and saves devices for recurring work.** What exists:

- A single Go executable that serves the embedded web interface and an authenticated HTTP API on `127.0.0.1:7502` (loopback unless network exposure is explicitly allowed; the default port is provisional). Through the API it opens Modbus TCP connections, reads coils, discrete inputs, holding and input registers (0x01–0x04) and writes coils and holding registers (0x05, 0x06, 0x0F, 0x10) with write mode, duplicate protection and a write journal, reads the device identification (0x2B/0x0E), and keeps a bounded operation history per connection with optional protocol tracing. It saves devices (connection settings and saved reads) in a file on this computer, only when the user saves one, and remembers the recent connections of each session in memory (see [HTTP API](#http-api-developer-preview) and [devices](#devices-and-saved-data-developer-preview)).
- The Modbus TCP building blocks in pure Go, tested against the specification; those beyond the eight standard read and write function codes and device identification are not reachable from the binary yet:
  - Framing: MBAP header encoding and decoding, strict frame parsing, bounded reading of frames from a TCP byte stream, and the size and function code rules that apply to every PDU, with structured protocol errors and fuzz tests; and a field-by-field annotation of request and response frames with the specification section of each field, for the frame inspector (fuzzed as well).
  - A TCP client for one server endpoint (see [connection behaviour](#connection-behaviour-developer-preview)).
  - The four standard read operations, Read Coils (0x01), Read Discrete Inputs (0x02), Read Holding Registers (0x03) and Read Input Registers (0x04), as Go methods of that client (see [read operations](#read-operations-developer-preview)).
  - The four standard write operations, Write Single Coil (0x05), Write Single Register (0x06), Write Multiple Coils (0x0F) and Write Multiple Registers (0x10), and the register functions Mask Write Register (0x16) and Read/Write Multiple Registers (0x17), as Go methods of that client that classify every write outcome (see [write operations](#write-operations-developer-preview)).
  - The file record and FIFO operations, Read File Record (0x14), Write File Record (0x15) and Read FIFO Queue (0x18), as Go methods of that client (see [file records and FIFO queue](#file-records-and-fifo-queue-developer-preview)).
  - Read Device Identification (0x2B/0x0E), and a bounded raw request for every other request, sent only under the function category (serial line only, user-defined, reserved, unassigned) the caller confirmed, as Go methods of that client (see [device identification and raw requests](#device-identification-and-raw-requests-developer-preview)).
  - Tested against in-process test servers written in this repository and, for the ten function codes up to 0x17, against two independent servers, PyModbus 3.16.1 and libmodbus 3.2.0, each in a container on Linux, by hand and in [CI](#testing-and-continuous-integration-developer-preview). Read Device Identification is tested against PyModbus only, since libmodbus does not implement it. For 0x14, 0x15 and 0x18 only the framing is tested against PyModbus, which answers them without storing data; libmodbus does not implement them. How to run the interoperability tests and what they cover: [testing](docs/testing.md).
  - **No conformance is claimed.** Every public function code the _MODBUS Application Protocol Specification V1.1b3_ defines for Modbus TCP is implemented on the client side except the content of the CANopen General Reference (0x2B/0x0D), which the specification leaves to a separate CiA document; only its framing is handled. No row of the compliance matrix counts as verified until a passing CI run is recorded there, and some rules of the _MODBUS Messaging on TCP/IP Implementation Guide V1.0b_ are covered only in part. The [compliance matrix](docs/compliance.md) records complete, partial, inapplicable and unsupported coverage for every section of both documents.
- The web interface (React, strict TypeScript, Vite, Tailwind CSS v4, shadcn/ui): light and dark theme, a responsive layout down to 320 px, the connection workflow (connect, see the connection's state, reconnect and disconnect), reading coils, discrete inputs, input and holding registers once per click, with addresses, numbers or legacy references such as `40001`, writing coils and holding registers with the four standard write function codes, each reviewed in a dialog, sent once and reported with its write outcome, a diagnostics view with device identification, the operation history and a frame inspector, named connections, devices with saved reads, recent connections, _Read again_, and polling that the user starts and stops: reads only, one request at a time (see [using the web interface](#using-the-web-interface-developer-preview)). Tested with component tests, an automated contrast test of the colour tokens, and end-to-end tests against the binary and PyModbus with automated accessibility checks, keyboard-only journeys, checks that no result is shown before the backend confirmed it, and browser-side security checks; what still needs manual testing (screen readers, usability, other browsers and systems) is listed in [testing](docs/testing.md#what-needs-manual-testing).
- A production container image, built with Podman from this repository with the [`Containerfile`](Containerfile): the same executable with the embedded web interface on a minimal non-root runtime image, published on `127.0.0.1` by default, with a [Compose example](compose.yaml); not published to a registry yet (see [Containers with Podman](#containers-with-podman-developer-preview)).
- Release automation, not used yet: [GoReleaser](.goreleaser.yaml) builds the six native executables (Linux, Windows and macOS on amd64 and arm64) with the web interface embedded, as archives with the license notices of everything compiled in and a `checksums.txt`, reproducibly; the [release workflow](.github/workflows/release.yml) verifies them, starts each one on its own platform, builds the multi-platform image from the same binaries, and on a version tag drafts a GitHub release and pushes the image to the GitHub Container Registry, for a maintainer to publish ([releasing](docs/releasing.md)).
- A [validation report](docs/validation.md) of the final audit before the first release (2026-10-31): every check executed, on which system, what passed, what could not be checked, known risks and remaining work.
- Design documents: [architecture](docs/architecture.md), [Modbus compliance matrix](docs/compliance.md), [testing](docs/testing.md), [security design](docs/security.md), [user experience](docs/ux/README.md), [architecture decisions](docs/adr/) and a [glossary](GLOSSARY.md).
- Development tooling: GitHub Actions CI and release workflows (see [testing and continuous integration](#testing-and-continuous-integration-developer-preview)), and maintenance scripts.

Planned, not yet implemented:

- The rest of the HTTP API: data types and word order for register values, reads larger than one request, the advanced function codes (Mask Write, Read/Write Multiple, file records, FIFO), the raw request endpoint with its category warnings, the event stream, and import and export of devices.
- The rest of the web UI (write journal, settings).
- The winget package (its first version needs Microsoft's review).
- In the UI: editing values in the results table, an automatic read-back after writes, the write journal, Mask Write and Read/Write Multiple, raw requests, a live traffic log, statistics, exporting the history, scans, data types such as 32-bit integers and floats, reads larger than one request, and importing and exporting devices.
- The interoperability and end-to-end tests on Windows and macOS (CI runs them on Linux only), and runtime tests of the linux/arm64, windows/arm64 and macOS amd64 binaries, which CI only builds (the release workflow starts all six and runs the Go tests on them; so far only in a dry run).

## Download and installation

Each version is on the [releases page](https://github.com/emanuel-sonnek/modbusly/releases) as an archive per system with the executable, `LICENSE`, `README.md` and `THIRD_PARTY_NOTICES.md`, plus `checksums.txt` (SHA-256). Versions follow [Semantic Versioning](https://semver.org/) (`v0.1.0`, `v0.2.0-rc.1`).

| System                                     | Archive                                   | Minimum version                 |
| ------------------------------------------ | ----------------------------------------- | ------------------------------- |
| Linux amd64, arm64                         | `modbusly_<version>_linux_<arch>.tar.gz`  | Kernel 3.2, any distribution    |
| Windows amd64, arm64                       | `modbusly_<version>_windows_<arch>.zip`   | Windows 10, Windows Server 2016 |
| macOS amd64 (Intel), arm64 (Apple silicon) | `modbusly_<version>_darwin_<arch>.tar.gz` | macOS 13 Ventura                |

The simplest way is a package manager, which needs no download by hand and avoids the warnings below: `brew install emanuel-sonnek/tap/modbusly` (macOS, Linux) or Scoop on Windows ([quick start](#quick-start)). Without one, verify the archive against `checksums.txt`, extract it and start the executable; nothing needs installing:

```sh
grep ' modbusly_0.1.0_linux_amd64.tar.gz$' checksums.txt | sha256sum -c   # macOS: shasum -a 256 -c
tar -xzf modbusly_0.1.0_linux_amd64.tar.gz && ./modbusly_0.1.0_linux_amd64/modbusly
```

```powershell
Expand-Archive modbusly_0.1.0_windows_amd64.zip -DestinationPath .   # verify first with Get-FileHash
.\modbusly_0.1.0_windows_amd64\modbusly.exe
```

The executables are not code-signed or notarized, so Windows SmartScreen and macOS Gatekeeper warn on the first start of a downloaded archive (not when installed with Homebrew or Scoop). Checksum commands for every system, the warnings and how to get past them, where Modbusly keeps its data, updating and uninstalling: [installation](docs/installation.md). Releases also publish the image `ghcr.io/emanuel-sonnek/modbusly` for linux/amd64 and linux/arm64.

What has been started where, as recorded in this repository: the linux/amd64 binary on Linux; the other five are cross-compiled and checked (build settings, embedded web interface), with no recorded run on their own systems. CI starts the windows/amd64 and macOS arm64 binaries (results on the repository's Actions page), and the release workflow starts all six on their own platforms before a release is drafted ([what it checks](docs/releasing.md#what-the-workflow-checks)).

## Using the web interface (developer preview)

```sh
bin/modbusly        # opens the browser and prints the launch link, for example http://127.0.0.1:7502/session?token=…
```

1. **Open the launch link.** Modbusly opens it in your default browser at startup, and also prints it; `--no-browser` only prints it. It starts a session in this browser and opens the start screen. Without it, the page explains where to find the link; after a restart of Modbusly, open the new one.
2. **New connection.** Enter the device's host: an IPv4 or IPv6 address or a host name. The port defaults to 502, the registered Modbus TCP port. Leave the unit identifier at 255 for a device connected directly to the network; for a device behind a gateway, enter its address (1–247). Connect and response timeouts (3 s and 2 s) are under _Advanced_. An optional _Name_ such as _Boiler room meter_ is shown instead of `host:port`. Every field explains itself and is checked as you leave it; _Connect_ with mistakes lists them and sends nothing. _Save as device_ saves the settings under their name as a [device](#devices-and-saved-data-developer-preview) without connecting.
3. **Connect.** Modbusly opens a TCP connection and sends nothing else: Modbus has no handshake, and Modbusly never sends a request on its own. The connection then shows as _Connected, no response yet_; _Responding_ appears only once the device has answered a Modbus request. _Cancel attempt_ returns to the form at once.
4. **If it fails**, the form keeps your input and says what happened, the likely cause and what to do: a refused connection offers _Check port_, an unknown or unreachable host _Edit host_, a timeout _Try again_. The operating system's message is under _Details_.
5. **The connection** has its own page, listed in the sidebar with its state: host, port, unit identifier, timeouts, write mode and the number of late or unmatched responses. If the device closes the connection, it shows as _Connection lost_ within about 2 seconds, with the likely cause and _Reconnect_.
6. **Read values** on the connection's page. Choose the data table (coils, discrete inputs, input registers or holding registers), the start and the quantity, then press _Read_ or `Enter`. The start accepts three notations, and the line below the field shows the address that will be sent before anything is read:
   - an **address** such as `0`, the zero-based protocol address of the Modbus specification;
   - a **number** such as `#1`, counted from 1 as many device manuals do (`#1` is address 0);
   - a **legacy reference** such as `40001` or `400001`, whose first digit names the data table (0 coils, 1 discrete inputs, 3 input registers, 4 holding registers); typing one switches the data table and says so.

   Five digits such as `40001` can be either an address or a legacy reference; the form then asks which one is meant (legacy reference by default). One request reads at most 125 registers or 2000 coils or discrete inputs, and the range must end at address 65535. The table shows each item's address, number and value: registers as unsigned decimal and hexadecimal, bits as ON/OFF and 1/0, exactly as the device sent them, and a _Name_ column for items that are points of the connection's device. For registers, _Show: Numbers and text_ adds a _Text_ column with the two ASCII characters of each register and the text of the whole range above the table, for names, serial numbers or firmware versions stored in registers; _Byte order_ reads each register high byte first (the default, `0x4441` is `DA`) or low byte first (`AD`), without reading again. A byte that is not printable, such as the 0x00 padding, shows as `·`, and trailing 0x00 bytes are left out of the text; the numbers stay as they were read, and the choice lasts for further reads and polling. Above the table: what was read, when (with the age) and the round-trip time; _Technical details_ shows the request and response frames. Values are a snapshot: Modbusly reads only when you press _Read_, _Read again_ (the range shown, once more) or start polling, never on its own, and marks values as _stale_ when the connection was lost after they were read or a later read failed.
   - **Polling** keeps values current: choose _Poll every_ (0.5 s to 60 s, default 1 s) and press _Start polling_. Modbusly reads the range at that interval, one request at a time: the next read goes out only after the device answered the previous one, and cycles missed meanwhile are skipped and counted, never queued. While polling, the range is fixed and the values show _Live_ with the time of the last update; values without an update for two intervals are marked _Stale_. Updates are not announced to screen readers. Polling only reads; it pauses while the browser tab is hidden and stops on _Stop polling_, when you leave the connection's page or close the tab (the read in flight is abandoned and never repeated), when the connection is lost, on an exception response, on a request Modbusly could not send, and after three failed reads in a row such as timeouts. Each poll read is a normal read in the operation history. A failed read says what happened, the likely cause and what to do, for example _Try address 99_ when an exception 02 suggests an off-by-one address; the Modbus exception code and name are shown, the full transaction under _Technical details_.

7. **Enable writes** only when you mean to change the device. Every connection starts _Read-only_; _Enable writes…_ in the connection's header asks for confirmation (focus starts on _Cancel_) and sends nothing to the device. While writes are enabled, the header shows _Writes enabled_ with an open lock; _Turn off writes_ makes the connection read-only again at once.
8. **Write values** in the _Write values_ section below reading, which is only shown while writes are enabled and names the device and unit identifier the writes go to. Choose coils or holding registers, the start (the same three notations as for reading) and the values: holding registers as `0`–`65535` or hexadecimal such as `0x00FF`, coils as `1`/`ON` or `0`/`OFF`, several separated by commas or spaces (at most 123 registers or 1968 coils, ending at address 65535). One value is written with Write Single Coil or Write Single Register, several with Write Multiple Coils or Write Multiple Registers; _Use Write Multiple … for a single value_ is for devices without the single-value functions. Mistakes are shown on their field, focus moves there, and nothing is sent.
9. **Review, then write.** _Review write…_ (or `Enter`) opens a dialog with the connection and unit identifier, the addresses, the function code, each address's current value from your latest read (with its age, or _not read_) next to the new value and its hexadecimal form, and warnings for several values, unit identifier 0 and writing again after an uncertain outcome. Focus starts on _Cancel_, and `Enter` or `Escape` right away closes the dialog without writing. Only _Write_ sends the write, once: further presses are ignored, the dialog stays open and cannot be closed until Modbusly answers, and nothing is ever retried automatically.
10. **The outcome** says what happened to the device: _Confirmed_ (the device acknowledged the write), _Rejected_ (the device refused it and nothing was changed, with the exception and _Edit and try again_), _Accepted_ (exception 05: still processing), _Nothing was sent_ (for example, the connection was not open), or _Outcome unknown_ when the write may have reached the device but no valid acknowledgement arrived: a timeout, a connection lost after sending, an invalid acknowledgement, exception 04, 08 or 0B, or no answer from Modbusly itself. An unknown outcome is announced as an alert and stays until dismissed; _Read current value_ reads the written range and compares it with what was written, and _Write again…_ reopens the review with the warning that the change may be applied twice. Success is never shown before a valid acknowledgement. Read values that a write may have changed are marked _stale_.
11. **Diagnostics** is a separate view of the connection (_Data_ | _Diagnostics_ below its header), so that everyday reading and writing show no raw protocol detail; the read form and values stay as they were when you switch back. It offers:
    - **Device identification** (FC 2B / 0E): basic, regular or extended objects, or one object by its ID (`0x80` or `128`). It is a read, so it works with writes turned off. The device's conformity level and each object are shown, as text where the bytes are printable ASCII and as hexadecimal otherwise; a device without support shows _Not supported by this device (exception 01)_.
    - **Operation history**: the latest 200 reads, writes, device identifications, connection attempts and connection losses of this connection, newest first, with time, function code and name, target, result (for example _Exception 02: Illegal Data Address_, _Timeout_, _Outcome unknown: Timeout_), round trip and duration. It is refreshed every 2 seconds and sends nothing to the device. _Clear history_ empties it.
    - **Record frames (protocol tracing)**, off by default: while it is on, the history also keeps the bytes of each request and response (including written values); without it, only timing and results are kept.
    - **Frame inspector**: _Inspect_ on a history entry, or _Show in diagnostics_ below a read's or write's technical details, shows the operation in plain language, the precise error (code, exception name with APP §7, message, rule), and every recorded frame field by field: its bytes, name, value and specification section, with fields that break a rule marked _Problem_.
12. **Disconnect** closes the connection and removes it, together with its history; the start screen then offers _Connect again…_ with the same settings.
13. **Devices** (_Devices_ in the sidebar) save the settings of a device and the reads you send to it again and again: _Save device…_ in the connection form (_New device_ in the device list opens it) asks for the device's name, prefilled with the form's name or `host:port`, shows where the device is stored, and then opens the device's form, the same form with the device's saved reads; add saved reads there (a label such as "Device name", data table, zero-based start address and quantity, for example holding registers from 52, 10 of them), also without a connection, and press _Save_. _Connect_ in a device's form connects with the settings as shown and saves nothing. The start screen lists the devices and the **recent connections** of this session; _Connect…_ next to a device opens its form, next to a recent connection it fills the connection form, and either puts focus on _Connect_, so one more press (or `Enter`) connects. Every connection lists its **saved reads** above the read form: one press fills the form and reads once, and a filter appears from 6 reads. _Save read…_ beside _Read_ keeps the form's range under a label, prefilled with the range. A new connection keeps them in memory only; _Save…_ in its header saves the connection with its reads as a device whenever you want (disconnecting with unsaved reads asks first). A connection of a device saves further reads into the device at once. _Edit settings…_ in a connection's header changes its name, host, port, unit identifier and timeouts and reconnects; the connection keeps its history, a new host, port or unit identifier turns writes off, and for a connection of a device _Also save to device_ saves the new settings there too. A device never enables writes, and changing or deleting it never changes an open connection. _Clear recent connections_ forgets the recent ones.

Every page has a URL, so back, forward and reload work. The theme follows the system and can be set to light or dark in the header; the menu says that the choice is stored in this browser only. The interface works with the keyboard alone, starting with a skip link, and on screens down to 320 px, where the sidebar becomes a menu. If Modbusly stops, a banner says so and offers _Retry_. When Modbusly serves the network (`--allow-remote`, always the case in the container image), a permanent warning says so.

Not yet in the interface: editing values in the results table, an automatic read-back and the write journal, data types other than unsigned 16-bit registers and their ASCII text, reads larger than one request, copying and exporting values or the history, raw requests, statistics, importing and exporting devices, and a keyboard shortcut for _Read again_. The read and write forms, their results, write outcomes and polling last while the connection's page is open (also while its diagnostics are shown); they are not kept when you open another page.

## HTTP API (developer preview)

The binary serves a JSON API under `/api/v1` for the bundled web interface; it is not a public API. Full reference: [`docs/api.md`](docs/api.md). Security design: [`docs/security.md`](docs/security.md).

- **Authenticated, even on loopback.** At startup Modbusly prints a launch URL with a random 256-bit token (`http://127.0.0.1:7502/session?token=…`). Opening it starts a session: an `HttpOnly`, `SameSite=Strict` cookie, valid until 12 hours without use or until Modbusly stops. Every API request needs that session. `MODBUSLY_TOKEN` (or `--token`, visible in the process list) sets a fixed token of at least 32 characters instead.
- **Protected against other web pages.** Requests for host names other than the loopback addresses and those allowed with `--allowed-host` are refused (DNS rebinding); state-changing requests need a matching `Origin` header; the API sends no CORS headers and accepts only JSON bodies up to 64 KiB with no unknown fields.
- **Sessions own their connections.** A session sees only the connections it opened; another session's connection IDs answer `404`. Ending a session, its idle timeout and stopping Modbusly close its connections.
- **Writes are deliberate.** A connection starts read-only; writes must be enabled on it first. Each write carries a client-generated `requestId`: a repeated submission returns the recorded outcome without sending again. Every write is sent at most once and reported with one of the five write outcomes (confirmed, not sent, rejected, accepted, unknown), recorded in the connection's write journal and logged.
- **Diagnostics first.** Reads, writes and device identification return the raw request and response frames, timing, protocol deviations and a classified error (exception with code and name, timeout, not connected, protocol error, cancelled). Each connection keeps an operation history of its latest 200 operations and connection events in memory; with protocol tracing switched on, also their frames, which `GET …/history/{id}` returns annotated field by field. Nothing of it is written to the log. Invalid input is refused with a problem response that names the field, and nothing is sent.
- **Devices and recent connections.** `GET`/`POST /api/v1/devices` and `GET`/`PUT`/`DELETE /api/v1/devices/{id}` manage the devices of this machine, validated field by field (`reads[3].quantity`); `GET`/`DELETE /api/v1/recent-connections` lists and clears the session's recent connections. Connections accept an optional `name` and `deviceId`; `PATCH` also changes the device reference and the connection settings.
- **Network exposure is explicit.** `--listen <address:port> --allow-remote` serves on other interfaces, with a startup warning naming every reachable address. Traffic is not encrypted; use it only on trusted networks or behind a TLS reverse proxy or SSH tunnel, and pass the proxy's name with `--allowed-host`.

```sh
bin/modbusly                                   # prints the launch URL
MODBUSLY_TOKEN=… bin/modbusly                  # fixed token, at least 32 characters
bin/modbusly --listen 0.0.0.0:7502 --allow-remote --allowed-host lab-pc.example
bin/modbusly --config-dir ./modbusly-config     # keep devices in another directory
# or set the port for every start in config.json next to devices.json: {"listen": "127.0.0.1:8080"}
```

## Devices and saved data (developer preview)

Modbusly writes to disk only when you save a device. Details, the file format and how to fix a damaged file: [`docs/devices.md`](docs/devices.md).

- **One file, on this computer.** Devices are kept in `devices.json` in the directory `modbusly` of the user configuration directory: `~/.config/modbusly` on Linux (or `$XDG_CONFIG_HOME/modbusly`), `~/Library/Application Support/modbusly` on macOS, `%AppData%\modbusly` on Windows; `--config-dir` or `MODBUSLY_CONFIG_DIR` chooses another directory (`/data` in the container image). Modbusly prints the file's path at startup, and the _Devices_ view shows it with _Copy path_. To back up your devices, copy this file ([backing up devices](docs/devices.md#backing-up-devices)). The directory is created with mode `0700` and the file with `0600` (on Unix); each save replaces the file atomically, so it is never left half-written.
- **What a device holds:** its name, host, port, unit identifier, connect and response timeout, and up to 256 saved reads (label, data table, start address, quantity). Nothing else: no launch token or session, no values read from a device, no write mode. Modbus TCP has no credentials, so there are none to store. At most 100 devices.
- **Never overwritten when damaged.** A file that cannot be read, is invalid, or comes from a newer version of Modbusly is left as it is; devices are then unavailable, and the interface shows the reason until the file is fixed or moved. Two Modbusly processes may use the same file; the last save wins.
- **Recent connections are not saved.** The last 10 connections of a session that reached _connected_ are kept in Modbusly's memory and end with the session or when Modbusly stops.
- **The browser stores** only the theme, in `localStorage`.

## Connection behaviour (developer preview)

The client in `internal/modbus/client` behaves as follows; the HTTP API exposes it as described above, and the web interface shows the connection states. Details and specification references: [architecture](docs/architecture.md#concurrency-and-connection-model) and [compliance matrix §8](docs/compliance.md#8-modbus-tcp-framing-and-connection-rules-tcp-guide).

- **One connection, kept open.** Each connection is one TCP connection, kept open across requests. Connecting sends nothing but the TCP handshake. Reconnecting is always explicit.
- **Explicit unit identifier.** Every connection names the unit identifier it sends; 0 is sent as 0. 255 is the recommended value for a device connected directly to the network.
- **Timeouts on every step.** Connect timeout 3 s and response timeout 2 s by default, each configurable from 0.1 s to 60 s. A connection that stays idle stays open; TCP keep-alive detects a vanished server after about a minute.
- **One request at a time.** Concurrent requests queue and are sent one after another; each gets the next 16-bit transaction identifier, wrapping from 65535 to 0. Responses that match no pending request, such as late answers after a timeout, are discarded and counted.
- **No automatic retries.** A request is sent at most once: never again after a timeout, a connection loss or a reconnect. Every failure says whether the request was sent, because after sending, the device may have acted on it.
- **Cancelling is safe.** Cancelling a queued request means it is never sent. Cancelling after sending returns at once, but the next request waits until the cancelled one has been answered or has timed out, so later answers cannot be mixed up.
- **Predictable states.** _Disconnected_, _connecting_, _connected_ (with _responding_ after the first valid response) and _lost_ with its cause. The connection is lost when the server closes it, on network errors, and when the server sends bytes that cannot be split into frames; a wrong function code or a malformed response is reported as a protocol error without closing the connection.

## Read operations (developer preview)

The client in `internal/modbus/client` has one method per read function code. It is an internal Go package, usable only inside this module; the HTTP API and the web interface expose these four reads. Rules and specification references: [compliance matrix §2.1](docs/compliance.md#21-request-and-response-details).

| Method                 | Function code | Quantity per request | Values              |
| ---------------------- | ------------- | -------------------- | ------------------- |
| `ReadCoils`            | 0x01          | 1–2000               | `[]bool`, true = ON |
| `ReadDiscreteInputs`   | 0x02          | 1–2000               | `[]bool`, true = ON |
| `ReadHoldingRegisters` | 0x03          | 1–125                | `[]uint16`          |
| `ReadInputRegisters`   | 0x04          | 1–125                | `[]uint16`          |

```go
c, err := client.New(client.Config{Address: "192.0.2.10:502", UnitID: client.DefaultUnitID})
if err != nil {
	log.Fatal(err)
}
defer c.Close()
ctx := context.Background()
if err := c.Connect(ctx); err != nil {
	log.Fatal(err)
}

// Addresses are zero-based: the registers a device manual numbers
// 108-110 have the addresses 107-109 (APP §4.4).
r, err := c.ReadHoldingRegisters(ctx, 107, 3)
var exception *modbus.ExceptionError
switch {
case errors.As(err, &exception):
	fmt.Printf("server answered with exception %d (%v)\n", exception.Code, exception.Code)
	return
case err != nil:
	log.Fatal(err)
}
for i, v := range r.Values {
	fmt.Printf("address %d: %d (0x%04X)\n", 107+i, v, v)
}
```

This is `ExampleClient_ReadHoldingRegisters` in [`internal/modbus/client/example_test.go`](internal/modbus/client/example_test.go), which the Go tests compile.

- **Zero-based addresses.** Every method takes the address carried in the PDU, 0–65535. A range that would end beyond address 65535, or a quantity outside the limits above, is rejected before anything is sent.
- **Raw values only.** Bits are returned in address order; each register is one 16-bit value, high byte first as the specification requires. Registers are never combined into 32-bit integers, floats or strings, and no word order is assumed.
- **Strict response checks.** The response must carry the request's function code, a byte count that matches the requested quantity, and exactly that many data bytes. Anything else is a protocol error and returns no values; the connection stays open.
- **Exception responses** are errors that wrap `*modbus.ExceptionError` with the exception code and its name, for example _Illegal Data Address_; a code the specification does not define is reported as _unknown exception code_.
- **Protocol deviations** that still allow decoding, such as non-zero padding bits after the last coil or a unit identifier that was not copied, are returned with the values in `Deviations`.
- **The transaction stays visible.** Every result, also with an error, holds the request and response ADUs and the timing; every error says whether the request was sent.

## Write operations (developer preview)

The client in `internal/modbus/client` has one method per write function code. Like the read methods, it is an internal Go package. The HTTP API exposes 0x05, 0x06, 0x0F and 0x10 with write mode, duplicate protection and the write journal, and the web interface writes with them after a review; 0x16 and 0x17 over HTTP and in the UI are planned. Rules and specification references: [compliance matrix §2.1](docs/compliance.md#21-request-and-response-details) and [§7](docs/compliance.md#7-exception-codes-app-7).

| Method                       | Function code | Quantity per request           | Values                                              |
| ---------------------------- | ------------- | ------------------------------ | --------------------------------------------------- |
| `WriteSingleCoil`            | 0x05          | 1                              | `bool`, true = ON (sent as 0xFF00, false as 0x0000) |
| `WriteSingleRegister`        | 0x06          | 1                              | `uint16`                                            |
| `WriteMultipleCoils`         | 0x0F          | 1–1968                         | `[]bool`, true = ON                                 |
| `WriteMultipleRegisters`     | 0x10          | 1–123                          | `[]uint16`                                          |
| `MaskWriteRegister`          | 0x16          | 1                              | And_Mask and Or_Mask, `uint16` each                 |
| `ReadWriteMultipleRegisters` | 0x17          | 1–121 written, then 1–125 read | `[]uint16` to write; returns the `[]uint16` read    |

```go
c, err := client.New(client.Config{Address: "192.0.2.10:502", UnitID: client.DefaultUnitID})
if err != nil {
	log.Fatal(err)
}
defer c.Close()
ctx := context.Background()
if err := c.Connect(ctx); err != nil {
	log.Fatal(err)
}

// Writes 0x000A and 0x0102 to the registers at addresses 1 and 2
// (APP §6.12). The write is sent once and never repeated.
r, err := c.WriteMultipleRegisters(ctx, 1, []uint16{0x000A, 0x0102})
switch r.Outcome {
case client.OutcomeConfirmed:
	fmt.Println("written")
case client.OutcomeUnknown:
	// The request may have reached the device: read back before
	// deciding whether to write again.
	fmt.Println("outcome unknown:", err)
default: // not sent, rejected, accepted
	fmt.Printf("%v: %v\n", r.Outcome, err)
}
```

This is `ExampleClient_WriteMultipleRegisters` in [`internal/modbus/client/example_test.go`](internal/modbus/client/example_test.go), which the Go tests compile.

- **Validated before sending.** A quantity outside the limits above or a range that would end beyond address 65535 is rejected, and nothing is sent. Building or validating a request never sends it. A single coil can only be written ON or OFF: the specification allows no other value, and the method takes a `bool`.
- **Sent exactly once.** Each call sends at most one request: never again after a timeout, a connection loss, a reconnect, a malformed answer or an exception response such as _Server Device Busy_.
- **Strict acknowledgement checks.** The response must repeat the request: Write Single Coil and Write Single Register echo address and value, Write Multiple Coils and Write Multiple Registers echo starting address and quantity, Mask Write Register echoes address and both masks, with nothing missing and nothing extra. Read/Write Multiple Registers is answered with the registers read instead, and its byte count must match the quantity to read. Anything else is a protocol error; the connection stays open.
- **Mask Write Register** sets and clears bits on the device: the server writes (current AND And_Mask) OR (Or_Mask AND NOT And_Mask), so bits that are 1 in And_Mask keep their value and the others take Or_Mask's bit. `modbus.MaskWriteRegisterRequest.Apply` previews the result for a known current value; the acknowledgement does not report the new contents, only a read-back does.
- **Read/Write Multiple Registers** writes first and reads second, in one transaction. The two ranges are checked independently (at most 121 registers written, 125 read, neither past address 65535) and may overlap; registers in both ranges are read with the values just written. The registers read are returned only when the outcome is confirmed. Exception 02 counts as rejected, as the specification requires both ranges to be checked before writing; PyModbus 3.16.1 is known to write first in that case ([testing](docs/testing.md#unsupported-operations-and-pymodbus-deviations)).
- **Every write has an outcome.** `WriteResult.Outcome` is one of:

  | Outcome            | Meaning                                                                                                                                                                                                                                                                                                                                    |
  | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
  | `OutcomeConfirmed` | The server acknowledged the write with a correct echo. The error is nil only in this case.                                                                                                                                                                                                                                                 |
  | `OutcomeNotSent`   | Nothing was sent: invalid request, not connected, or cancelled while waiting. The device cannot have changed.                                                                                                                                                                                                                              |
  | `OutcomeRejected`  | Exception 01, 02, 03, 06 or 0A: the server or gateway did not perform the write.                                                                                                                                                                                                                                                           |
  | `OutcomeAccepted`  | Exception 05 _Acknowledge_: accepted, completion not confirmed.                                                                                                                                                                                                                                                                            |
  | `OutcomeUnknown`   | The request may have reached the device, but nothing says whether it was applied: response timeout, connection lost or closed after sending, cancelled after sending, malformed acknowledgement, or exception 04, 08, 0B or an undefined code. It is never reported as failed or as successful; only a read back shows the device's state. |

- **The transaction stays visible.** As for reads, every result holds the request and response ADUs, the timing and any protocol deviations, also when the write failed.

## File records and FIFO queue (developer preview)

The client in `internal/modbus/client` also has methods for the file record and FIFO function codes. Their HTTP API and UI are planned. Rules and specification references: [compliance matrix §2.1](docs/compliance.md#21-request-and-response-details).

| Method            | Function code | Per request                                                                                                                                         | Values                                              |
| ----------------- | ------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------- |
| `ReadFileRecord`  | 0x14          | 1–35 ranges (`modbus.FileRecordRange`: file, record number, number of records); response at most 245 bytes, so at most 121 records in one range     | `[][]uint16`, one slice per range                   |
| `WriteFileRecord` | 0x15          | 1–27 sub-requests (`modbus.FileRecordData`: file, record number, values); request data at most 251 bytes, so at most 122 records in one sub-request | `[]uint16` per sub-request; returns a `WriteResult` |
| `ReadFIFOQueue`   | 0x18          | One FIFO pointer address, 0–65535                                                                                                                   | `[]uint16`, the 0–31 queued registers               |

- **Files and records.** A file holds records 0–9999; a record is one 16-bit register. File numbers are 1–65535; numbers above 10 are valid but may not work with legacy equipment. A range or sub-request that has no records, uses file 0 or ends beyond record 9999 is rejected before anything is sent, as is a request whose request or expected response would not fit the limits above.
- **No framing details to fill in.** The methods take files, record numbers and values; the reference type (always 6), byte counts and record lengths are derived from them.
- **Strict response checks.** Read File Record must return one sub-response per range, in order, each with reference type 6 and exactly the requested number of records; Write File Record's acknowledgement must echo the request byte for byte, and a differing byte is reported with its field. Anything else is a protocol error; the connection stays open.
- **Write outcomes** of Write File Record follow the table of the write operations. Exception 08 _Memory Parity Error_, which the specification uses for the file record functions, makes the outcome unknown, like 04.
- **Read FIFO Queue** returns the queued registers without removing them from the queue; an empty queue gives an empty list. A FIFO count above 31, or a byte count that does not match it, is a protocol error. Which registers form the queue is up to the device.

## Device identification and raw requests (developer preview)

The client in `internal/modbus/client` reads a device's identification and sends raw requests. Device identification is available in the HTTP API (`POST …/device-identification`, bounded to 80 s per access) and in the web interface's diagnostics view; the raw request's HTTP API and UI are planned (they need write mode, a review and category warnings). Rules and specification references: [compliance matrix §1 and §2.1](docs/compliance.md#21-request-and-response-details).

| Method                           | Function code                   | Request                                                                                                                           | Result                                                                                       |
| -------------------------------- | ------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `ReadDeviceIdentification`       | 0x2B/0x0E, codes 01–03          | Category: `modbus.ReadDeviceIDBasic` (objects 0x00–0x02), `ReadDeviceIDRegular` (0x00–0x7F) or `ReadDeviceIDExtended` (0x00–0xFF) | Every object in the order received, the conformity level, and each transaction of the stream |
| `ReadDeviceIdentificationObject` | 0x2B/0x0E, code 04              | One object ID, 0x00–0xFF                                                                                                          | That object and the conformity level                                                         |
| `RawRequest`                     | Any request function code 1–127 | The PDU and the function category it was confirmed as                                                                             | The response PDU, unchanged, and a write outcome                                             |

- **Streams that need several transactions.** A device whose identification does not fit one response says so (_More Follows_) and names the object to continue with; the method asks again from there until the stream is complete. A device that names an object ID already asked for in the same stream would repeat itself without end, so the stream stops with a protocol error; a stream therefore has at most 256 transactions, each with its own response timeout.
- **What the device supports.** A device asked for more than it supports answers at its own conformity level, which the result reports. Values are returned as bytes; the specification types the standard objects as ASCII strings.
- **Strict response checks.** The response must repeat the MEI type and the Read Device ID code, carry a defined conformity level and More Follows value, and contain exactly the objects it announces; for a single object, exactly the requested one. Anything else is a protocol error and returns no objects. Differences that still leave the response usable, such as missing mandatory objects, an object outside the requested category or a non-ASCII value in a standard object, are reported as protocol deviations with the transaction that showed them.
- **Raw requests are bounded.** `RawRequest` is for requests without a typed method: serial-line-only, user-defined, reserved and unassigned function codes, and the CANopen General Reference (0x2B/0x0D). The caller names the category it confirmed (`modbus.ClassifyRequest` computes it); a request of another category, an invalid function code, more than 253 bytes, Diagnostics (0x08) without its sub-function or 0x2B without its MEI type is not sent. A raw request is one ordinary transaction, sent once and never repeated, and is classified like a write; _confirmed_ only means the server answered normally. Its response is never decoded, except that a response to 0x2B must repeat the MEI type.

## Build from source (developer preview)

Requires Go 1.27 and Node.js 24 LTS; the built binary needs no Node.js.

```sh
scripts/build.sh   # builds the frontend and bin/modbusly with it embedded
bin/modbusly       # opens the browser with the launch URL it prints
scripts/e2e.sh     # end-to-end tests of the web interface (Podman)
```

Implemented security defaults: loopback only unless `--allow-remote` is given, an authenticated API with Host and Origin checks and no CORS, a strict Content-Security-Policy and related headers on every response, connections read-only until writes are enabled, writes never retried, and timeouts on every HTTP request and Modbus operation. The web interface shows a permanent warning when Modbusly is exposed on the network, enables writes only after a confirmation, and sends a write only from its review dialog, once (see the [security design](docs/security.md)). Setup, checks, Windows commands and troubleshooting: [`docs/development.md`](docs/development.md).

## Containers with Podman (developer preview)

The image contains only the static Modbusly executable with the web interface embedded, on distroless static: no shell, Node.js, Python or libmodbus. It runs as a non-root user, also under rootless Podman, and connects to every Modbus TCP device the host can reach, without host networking. Podman is open source and available for Linux, Windows and macOS. Releases publish it as `ghcr.io/emanuel-sonnek/modbusly:<version>`, with binaries byte-identical to the Linux release archives ([installation](docs/installation.md#container-image)).

```sh
podman build --format docker -t modbusly .   # --format docker keeps the health check
podman run -d --name modbusly --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  -p 127.0.0.1:7502:7502 -v modbusly-data:/data modbusly
podman logs modbusly          # the launch link, http://127.0.0.1:7502/session?token=…

BUILDAH_FORMAT=docker podman compose up -d --build  # the same with compose.yaml (podman-compose 1.6 or later)
```

Inside the container Modbusly listens on `0.0.0.0:7502`; the published port decides who can reach it, and the examples publish on this machine's loopback address only. Configuration through environment variables: `MODBUSLY_LISTEN` (address and port; host and container port must match), `MODBUSLY_TOKEN` (a fixed launch token), `MODBUSLY_ALLOWED_HOSTS` (further addresses the browser may use) and `MODBUSLY_CONFIG_DIR` (`/data`, where devices are saved). Devices in other containers are reached by name on a shared network, devices on the host as `host.containers.internal`.

**Serving the web interface to other machines** needs a port published on a reachable address and that address in `MODBUSLY_ALLOWED_HOSTS`; every user still needs the launch token. Anyone with the token can read and write devices through Modbusly, and plain HTTP sends the token, the session and device data unencrypted, so use it only on trusted networks or through an SSH tunnel or a TLS reverse proxy. Configuration, network scenarios, the security risks and how the image is tested: [`docs/podman.md`](docs/podman.md).

## Testing and continuous integration (developer preview)

Run the tests locally before pushing; [`docs/development.md`](docs/development.md#checks) lists every check with its exact command, and [`docs/testing.md`](docs/testing.md) explains each kind of test.

```sh
go test ./...                       # Go unit, fuzz seed, client, API and startup tests
(cd web && npm ci && npm test)      # frontend component tests (Node.js 24)
scripts/interop-pymodbus.sh         # interoperability with PyModbus (Podman)
scripts/interop-libmodbus.sh        # interoperability with libmodbus (Podman)
scripts/e2e.sh                      # Playwright in Chromium and Firefox (Podman, bin/modbusly)
scripts/podman-smoke.sh             # builds and tests the production image (Podman)
```

The GitHub Actions workflow [`.github/workflows/ci.yml`](.github/workflows/ci.yml) runs the Linux jobs on every pull request that changes more than documentation, and the full set, Windows and macOS included, weekly and on demand; before a release, the release workflow runs it and tests all six platforms itself. It checks formatting, `go vet`, staticcheck and `govulncheck`; runs the Go tests with the race detector on Linux; runs `npm audit`, the TypeScript check, ESLint, Vitest and the frontend build; builds the six targets with `CGO_ENABLED=0` and smoke-tests the production binary; runs both interoperability suites and the Playwright tests (Chromium on pull requests, also Firefox in full runs); smoke-tests the production image with Podman; and checks the documentation's links, the shell scripts and the workflow itself. Its token is read-only and it uses no secrets. Results are on the repository's Actions page.

What CI runs on which platform:

| Platform                                | In CI                                                                                                                                                  |
| --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Linux amd64                             | Every check, including interoperability and end-to-end tests and the container image                                                                   |
| Windows amd64, macOS arm64              | Weekly, on demand and before a release: Go tests, and the production binary started: web interface, session and a Modbus read through the API against a test server written in this repository |
| Linux arm64, Windows arm64, macOS amd64 | Built only, never started                                                                                                                              |

Interoperability and end-to-end tests need Linux containers and run on Linux only; nothing in CI uses a real Modbus device. Details: [continuous integration](docs/testing.md#continuous-integration).

The release workflow [`.github/workflows/release.yml`](.github/workflows/release.yml) runs all of CI again for a version tag, verifies the release archives, and starts each release binary on a runner of its own platform (Linux, Windows and macOS on amd64 and arm64) before it drafts a release; [releasing](docs/releasing.md). Publishing a release also updates the Homebrew and Scoop packages.

## Development

How to build, run and check Modbusly from source, and the conventions every change follows: [development](docs/development.md).

## License

MIT, see [`LICENSE`](LICENSE).
