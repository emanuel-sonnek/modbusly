---
status: accepted
---

# Devices hold saved reads, not named points

A device profile saved the connection settings of a device and **points**: a name for one item of a data table, shown in a *Name* column when a read covered it. In practice that saved little work. What users repeat when they test a device is the read itself: "holding registers from 52, 10 of them, the device name", typed again in every session. A name for one register does not spare that typing, and the planned extensions of points (data types, scaling, units, writable flags) would grow a per-item model before the basic reuse works.

Modbusly therefore replaces device profiles with **devices**: a free-text name, the connection settings and **saved reads**, each a label, a data table, a start address and a quantity. A saved read is exactly what the read form sends, so it is valid under the same limits (APP §4.4, §6.1–§6.4: 1–2000 coils or discrete inputs, 1–125 registers, ending at address 65535 at the latest) and can be sent with one action. Saved reads are edited in the device editor without a connection, and saved from the read form of an open connection.

"Device" is the term everywhere, in the UI, the API (`/api/v1/devices`), the file (`devices.json`) and the code (`internal/device`), so that the glossary has one word for the thing users save. *Server* stays the term for the Modbus device on the network.

## Considered options

- **Keep points and add saved reads.** Two concepts for overlapping needs, and points still had no use beyond a column label.
- **Points with data types and scaling first** (the original plan, [workflows](../ux/workflows.md) §4). A larger model, and still no answer to repeating a read.
- **Saved reads only** (chosen). The smallest model that removes the repeated typing; data types and presentation can come later as options of a read.

## Consequences

- The *Name* column of the results table is gone; nothing in the read path depends on a device.
- No migration: no release carried device profiles. A `profiles.json` in the configuration directory is neither read nor changed nor deleted ([devices](../devices.md#where-the-file-is)).
- A saved read only reads: nothing that writes is saved, and a device still never enables writes. This supersedes the consequence in [ADR 0003](0003-write-safety-model.md) that profiles may request writes to start enabled.
- Display options such as the text view and a poll interval are not part of a saved read; they can be added later without changing what is sent.
