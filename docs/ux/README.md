# User experience

**Status: implemented in part.** Implemented: the design tokens, the application shell (header, sidebar, main region, status bar, skip link, narrow-screen menu, theme switch), the start screen, the new connection form and the connection workspace header with its states. Implemented: reading the four data tables on the connection page, with address notation, results table, freshness and stale marking, and read errors. Implemented: the write mode switch with its confirmation, and writing coils and holding registers from a write section through the review dialog (W4), with every write outcome including the unknown outcome banner (W5) and an explicit read-back; J2 differs in that values are entered in the write section, not edited in the table, and the read-back is a button, not automatic. Implemented (re-scoped): connection names, devices (list and editor; with saved reads), recent connections and *Connect…* on the start screen, *Read again*, and polling started and stopped by the user (J4 in part; workflows §1, §2, §4). Everything else is design. These documents define the user experience the roadmap builds; usability is a product requirement, verified by [acceptance criteria](acceptance-criteria.md) like any other.

| Document | Contents |
| --- | --- |
| This file | Principles, users, user journeys, navigation and information architecture |
| [`workflows.md`](workflows.md) | Connection, reading, writing, devices, errors and recovery, advanced diagnostics |
| [`design-system.md`](design-system.md) | Light/dark design system, components, status language, accessibility |
| [`wireframes.md`](wireframes.md) | Low-fidelity wireframes of the main screens |
| [`acceptance-criteria.md`](acceptance-criteria.md) | Measurable usability acceptance criteria and how they are verified |

Terms follow [`GLOSSARY.md`](../../GLOSSARY.md); in the UI, too, it says *server*, *unit identifier* and *address*, never *slave* or *offset*.

## Principles

1. **Reading is free, writing is deliberate.** Reads never ask for confirmation. Writes need write mode, a review and an explicit action, and their outcome is reported truthfully ([ADR 0003](../adr/0003-write-safety-model.md)).
2. **Truthful state.** Never present a stale value as live, an unknown write outcome as success, or a TCP connection as a responding device.
3. **Explain, then offer the next step.** Every error says what happened, the likely cause in plain language, and one primary recovery action. The Modbus detail (exception code, frame) is one click away, never missing.
4. **Simple first, depth on demand.** The beginner path needs only host, data table, address and quantity. Experts get keyboard shortcuts, a command palette, compact density, raw frames and advanced function codes without switching modes.
5. **Speak the manual's language.** Device manuals list addresses, numbers or legacy references such as `40001`. Modbusly accepts all three and always shows the address it will send.
6. **Accessible by construction.** WCAG 2.2 AA, fully keyboard operable, light and dark themes with verified contrast ([`design-system.md`](design-system.md)).
7. **Fast feedback.** Every action shows a visible response within 100 ms; anything slower shows progress.

## Users

| User | Goal | Knows | Needs from Modbusly |
| --- | --- | --- | --- |
| **Beginner**: technician commissioning a device, student, IT staff asked to "check the meter" | Read a few values listed in the device manual; maybe change one setting | The device's IP address and a register table from the manual | Guidance on unit identifier and addressing, safe defaults, plain-language errors |
| **Practitioner**: automation engineer or integrator | Verify a device's register map, set parameters, watch values while testing a process | Modbus data model, function codes, word order issues | Fast range reads, data types, polling, devices, efficient keyboard use |
| **Troubleshooter**: on-call maintainer or interoperability tester | Find out why communication fails or values look wrong | Network basics, often Modbus in depth | Traffic log, frame inspector, timing statistics, exception details, scans, export for reports |

## User journeys

Each journey lists its success criterion; [`acceptance-criteria.md`](acceptance-criteria.md) turns them into tests.

**J1 First read (beginner).** Starts Modbusly, the browser opens on the start screen → *New connection* → enters host, keeps port 502, keeps unit identifier 255 (inline help explains when to change it) → *Connect* → workspace opens on the Data tab → picks *Holding registers*, types `40001` from the manual, sees "→ holding register, address 0", quantity 10 → *Read* → table shows ten values with address, number, raw hex and value. *Success:* values on screen within 3 minutes of first launch, no documentation needed.

**J2 Change a setpoint safely (practitioner).** Reads the setpoint → enables write mode (confirmation explains what it means) → edits the value in the table → review shows connection, unit, address, current value with its age, new value, raw register and function code → *Write* → outcome *confirmed*, automatic read-back shows the new value. *Failure branch:* timeout → *unknown outcome* banner; *Read current value* resolves it. *Success:* the user can state whether the device holds the new value.

**J3 Device does not answer (troubleshooter).** Read times out → the error names the likely causes in order (wrong unit identifier, device behind a gateway, firewall) and offers *Try unit identifier 1* and *Open traffic log* → traffic log shows requests without responses and the timeout value → user changes the unit identifier → read succeeds. *Success:* the cause is identified without external tools.

**J4 Watch values live (practitioner).** Selects a range → *Poll every 1 s* → values update in place, changed cells highlighted briefly, last update time visible → connection drops → values marked stale, polling paused, *Reconnect* offered. *Success:* the user never mistakes stale data for live data.

**J5 Reuse a device (practitioner).** Saves the connection and the reads they need, such as "Device name" (holding registers from 52, 10 of them), as a device → next day opens Modbusly → *Devices* → *Connect…* → chooses "Device name" and reads it. Imports a colleague's device file; validation reports problems per line. *Success:* zero re-entry of settings and ranges.

**J6 Investigate an interoperability problem (troubleshooter).** Opens Diagnostics → traffic log → selects a response flagged *protocol deviation* → frame inspector shows every field with its specification section and the deviation (for example non-zero padding bits) → exports the traffic as JSON for a bug report. *Success:* the deviation can be cited precisely.

**J7 Identify an unknown device (troubleshooter).** Device tab → *Read device identification* shows vendor, product code and revision, or a plain explanation if the device does not support it → Diagnostics → unit identifier scan over 1–247 with a chosen read → list of responding units. *Success:* responding units found without writes.

## Navigation and information architecture

```text
Modbusly
├── Start                       first run: "New connection", recent connections, devices
├── Connections (sidebar)       one entry per open connection, with status and write mode
│   └── <connection> workspace
│       ├── Data                read, write, poll; saved reads
│       ├── Device              identification, device in use, connection settings
│       ├── Diagnostics         traffic log, frame inspector, statistics, scans, raw request
│       └── Journal             write journal with outcomes and read-back results
├── Devices                     library: create, edit, import, export
└── Settings                    theme, density, address notation, defaults, about
```

Layout regions (desktop): a sidebar with connections and global navigation; the workspace with a connection header (name, host:port, unit identifier, state, write mode switch) above the tabs; a status bar with request in flight, last round-trip time and error count. Below 768 px the sidebar collapses into a menu button and the header wraps; nothing requires horizontal page scrolling except data tables, which scroll within their own region.

Navigation rules:

- The URL reflects the open connection, tab and range so that browser back/forward and reload work.
- `Ctrl/⌘+K` opens the command palette (connect, read, poll, switch tab, toggle theme); every command also exists as a visible control.
- Keyboard shortcuts are listed under *Settings → Keyboard shortcuts* and shown in tooltips; none uses a single character key without a modifier, so they cannot fire while typing.
- Write mode and exposure state are always visible in the header and status bar; neither hides behind a menu.
