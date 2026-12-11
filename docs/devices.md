# Devices

**Status: implemented (replaces the earlier device profiles).** A device saves the connection settings of one server and the reads you send to it again and again, so that recurring work does not start with typing the same settings and ranges again. Devices are kept in one JSON file on the computer that runs Modbusly. Code: `internal/device` (schema, validation, storage), `internal/httpapi/devices.go` (API), `web/src/features/devices/` (UI). Why saved reads replaced named points: [ADR 0005](adr/0005-devices-hold-saved-reads.md).

The new connection form and a device's form are one form ([`ux/workflows.md`](ux/workflows.md) §4). A connection lists its saved reads, and *Save read…* keeps the read form's range from an open connection; a connection without a device keeps them in memory until *Save…* saves the connection as a device. The settings of an open connection can be edited, and *Also save to device* (off by default) saves them to its device. Planned, not implemented yet: import and export ([`ux/workflows.md`](ux/workflows.md) §4).

Related documents: [HTTP API](api.md#devices), [security design](security.md#persisted-data), [glossary](../GLOSSARY.md).

## What is saved, and when

A device is written only when the user saves it: *Save device* in the dialog that *Save device…* in the new connection form opens, or *Save* in the device's form. The dialog asks for the device's name and says where it is stored: on the computer that runs Modbusly, in the file of [Where the file is](#where-the-file-is), not in the browser. Saved reads are edited in the device's form, without a connection; *Connect* there saves nothing. *Save read…* in an open connection appends the read form's range with a label to the connection's device; a connection without one keeps it with the connection in memory. *Save…* in the header of such a connection saves its settings and saved reads as a device, names the connection after it and refers the connection to it (`PATCH` with `deviceId`, `reads: []` and `name`). A device holds:

| Field | Meaning | Rule |
| --- | --- | --- |
| `name` | Shown on the start screen and as the name of connections opened with the device | 1–64 characters, no control or formatting characters, no white space around it; unique among the devices without regard to case |
| `host` | IPv4 or IPv6 address (without brackets) or host name | the rules of a connection (RFC 1123 labels, at most 253 characters) |
| `port` | TCP port | 1–65535 |
| `unitId` | Unit identifier sent in every request (TCP §4.4.1.2) | 0–255 |
| `connectTimeoutMs`, `responseTimeoutMs` | Timeouts of a connection | 100–60000 |
| `reads` | Saved reads | at most 256; see below |

A saved read describes one read request:

| Field | Meaning | Rule |
| --- | --- | --- |
| `label` | Free text such as "Device name" | rules of the device name; unique within the device without regard to case |
| `table` | `coils`, `discreteInputs`, `inputRegisters` or `holdingRegisters` | |
| `address` | Start address, zero-based, as sent in the request (APP §4.4: the item a device manual calls number 1 or `40001` has address 0) | 0–65535 |
| `quantity` | Number of items | 1–2000 for coils and discrete inputs (APP §6.1, §6.2), 1–125 for registers (APP §6.3, §6.4); `address + quantity` is at most 65536 |

The same range may be saved under different labels. A saved read only reads: nothing that writes is saved.

Not saved, ever: the launch token or session, values read from a server, write outcomes, the operation history, display options such as the text view, and the write mode. A device cannot enable writes: every connection, also one opened with a device, starts read-only ([ADR 0003](adr/0003-write-safety-model.md)). Modbus TCP has no credentials, so there are none to store.

Opening a connection with a device copies its settings. The connection keeps the device's ID as a reference only; changing or deleting the device never changes an open connection.

A connection's own saved reads are not saved either until the user saves them in a device: Modbusly keeps them in memory with the connection (`reads` in [the API](api.md#get-apiv1connectionsid)), with the rules above, and forgets them when the connection is closed, the session ends or Modbusly stops.

Recent connections are not saved either: Modbusly keeps the settings of the last 10 connections of each session that reached *connected* in memory, and forgets them when the session ends or Modbusly stops.

## Where the file is

`devices.json` in the directory given with `--config-dir`, or by default in `modbusly` inside the user configuration directory (Go's `os.UserConfigDir`):

| Platform | Default file |
| --- | --- |
| Linux and other Unix | `$XDG_CONFIG_HOME/modbusly/devices.json`, or `~/.config/modbusly/devices.json` |
| macOS | `~/Library/Application Support/modbusly/devices.json` |
| Windows | `%AppData%\modbusly\devices.json` |

The environment variable `MODBUSLY_CONFIG_DIR` sets the directory when `--config-dir` is not given; the container image sets it to `/data` ([`podman.md`](podman.md#saved-data)). Modbusly logs the path at startup, and the *Devices* view shows it ("Stored in … on the computer that runs Modbusly.") with *Copy path* where the browser allows copying (on `127.0.0.1` or `localhost`; on another `http` address, select the path instead). Without a configuration directory (no home directory, for example in a minimal container) and without `--config-dir`, devices are unavailable and the rest of Modbusly works.

A `profiles.json` that an earlier development version of Modbusly wrote in the same directory is neither read nor changed nor deleted. Its device profiles are not taken over; delete the file when you no longer need it.

## Backing up devices

Copy `devices.json` from the path shown under *Devices* or printed at startup. Copying while Modbusly runs is safe: each save replaces the file in one step ([How the file is written](#how-the-file-is-written)), so a copy holds either the old or the new state, never a mixture. To restore, stop Modbusly, put the copy back in the same place and start it again; a file with an error is refused and left as it is ([A file Modbusly cannot use](#a-file-modbusly-cannot-use)). In the container image the shown path is inside the container: copy the file from the volume mounted on `/data` ([`podman.md`](podman.md#saved-data)). Export and import of devices through the browser are planned.

## File format

Schema version 1, UTF-8 JSON, written with two-space indentation:

```json
{
  "schemaVersion": 1,
  "devices": [
    {
      "id": "3f2a…(32 hexadecimal digits)",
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
      "createdAt": "2026-10-29T11:00:00.123Z",
      "updatedAt": "2026-10-29T11:00:00.123Z"
    }
  ]
}
```

- `id` is random (128 bits), never derived from the content, and names the device in the API (`/api/v1/devices/{id}`).
- Devices are written ordered by name; timestamps are UTC with milliseconds.
- Reading is strict: unknown fields, a missing or other `schemaVersion`, duplicate IDs or names, invalid values, more than 100 devices and files larger than 8 MiB are refused. The error names the place, for example `devices[2].reads[0].quantity: must be 1 to 125`.

## Limits

| Limit | Value |
| --- | --- |
| Devices | 100 |
| Saved reads per device | 256 |
| Name of a device, label of a saved read | 64 characters |
| File read | 8 MiB (a file at both limits above, with short labels, holds about 3.6 MB) |
| Request body of `POST`/`PUT` | 64 KiB, as every API request |

## How the file is written

- Every operation reads the file again, so a change by a second Modbusly process using the same directory is seen. Within one process, changes are serialised; across processes, the last save wins.
- A change is written to a temporary file in the same directory, synced to disk, and renamed over `devices.json`, so a crash or power loss leaves the old or the new file, never a mixture. The directory is synced afterwards where the platform allows it.
- The directory is created with mode `0700` and the file with `0600` on Unix; an existing directory keeps its mode. On Windows, the file inherits the permissions of the user profile directory.
- No part of the path comes from a request: the file name is fixed, and IDs in request paths are checked to be 32 hexadecimal digits before they are compared. `GET /api/v1/devices` reports the path; nothing sets it.

## A file Modbusly cannot use

A file that cannot be read, is not valid, or has a newer schema version (written by a newer Modbusly) is **never overwritten**. Until it is fixed or moved, every device operation answers `503 devices_unavailable` with the reason and path, the start screen and the *Devices* view show that reason, and saving is refused. Connections without a device are not affected.

To recover: fix the place the message names, or move the file away (Modbusly then starts with no devices), and press *Retry*.

Editing the file by hand is possible while Modbusly runs, as long as the result follows the format above.
