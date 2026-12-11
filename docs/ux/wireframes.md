# Low-fidelity wireframes

**Status: design; W1, W2, W3 and W8 implemented in part; W4 and W5 implemented without connection names, the item names and units they show, and the journal (differences in [`workflows.md`](workflows.md) §3); W6 implemented in part as the Diagnostics view (differences in [`workflows.md`](workflows.md) §6); W1, W2, W3, W7 and W9 extended in part with devices, names, recent connections and polling (differences in [`workflows.md`](workflows.md) §1, §2, §4).** Layout and content only; visual styling comes from [`design-system.md`](design-system.md). `[ ]` marks buttons, `( )` options, `[x]` toggles, `▾` menus.

Implemented differences: W1 lists the open connections, *Devices* and *Recent connections* (each with *Connect…*, which opens the device's form W7, or W2 filled for a recent connection, and puts focus on *Connect* instead of connecting at once), and after a disconnect offers *Connect again…*; there is no *Open device ▾* menu, and *Devices* is a sidebar link to a list view. W2 has *Name* and *Save device…*, which opens *Save as a device* with the device name and where it is stored (without *Cancel* moving after it); the theme switch is a menu in the header, and there is no settings view yet. W7 is W2 for a saved device: the settings as its fields and the saved reads as rows of *Label*, *Data table*, *Start address* and *Quantity*, with *Connect*, *Save*, *Cancel* and *Delete…* (no schema label, *Export* or *Import*); errors show on their field and in a summary. W3's header exists with state and write mode (shown, not switchable yet); its tabs and the status bar's request figures do not. W3's read form and table exist without tabs, *Type*, *Copy*, *Export CSV* and *Add to device*; *Poll* is a *Poll every* choice with *Start polling* / *Stop polling* beside *Read*, freshness while polling is a *Live* or *Stale* line above the table instead of a badge; the data table is a radio group, an ambiguous start such as `40001` gets a choice below the field, and freshness is shown once above the table instead of an *Updated* column ([`workflows.md`](workflows.md) §2). W9's stale marking exists for read values; polling stops (instead of pausing) when the connection is lost and is started again by the user. W3's tabs are a *Data* / *Diagnostics* navigation below the header. W6 is an operation history (one row per read, write, device identification or connection event, not per ADU) without *Pause*, *Filter*, *Search* and *Export*; the frame inspector shows the selected entry's request and response field by field with *Bytes*, *Field*, *Value* and *Specification*, and device identification is a section of the same view instead of a Device tab.

## W1 Start screen (first run)

```text
┌──────────────────────────────────────────────────────────────────────────┐
│ Modbusly                                             [◐ Theme] [⚙]       │
├──────────────┬───────────────────────────────────────────────────────────┤
│ CONNECTIONS  │  Welcome to Modbusly                                      │
│  (none yet)  │  Connect to a Modbus TCP device to read and write data.   │
│              │                                                           │
│ [+ New]      │   [+ New connection]        [Open device ▾]              │
│              │                                                           │
│ Devices     │  Recent                                                   │
│ Settings     │   meter-hall-2   192.168.10.40:502  unit 255   [Connect]  │
│              │   plc-line-1     10.0.0.15:502      unit 1     [Connect]  │
├──────────────┴───────────────────────────────────────────────────────────┤
│ Local only at 127.0.0.1:port                                  v0.x       │
└──────────────────────────────────────────────────────────────────────────┘
```

## W2 New connection

```text
┌ New connection ─────────────────────────────────────────────┐
│ Name             [ meter-hall-2                          ]  │
│ Host *           [ 192.168.10.40                         ]  │
│ Port             [ 502   ]  502 is the registered Modbus port│
│ Unit identifier  [ 255   ]  ⓘ Leave 255 for a device on the  │
│                             network; behind a gateway use    │
│                             the device address (1–247).      │
│ ▸ Advanced (timeouts)                                        │
│                                                              │
│            [Save device…]  [Cancel]   [ Connect ]           │
└──────────────────────────────────────────────────────────────┘
```

## W3 Connection workspace, Data tab

```text
┌──────────────┬───────────────────────────────────────────────────────────┐
│ CONNECTIONS  │ meter-hall-2  192.168.10.40:502 · unit 255                │
│ ● meter-ha.. │ ✓ Responding · 12 ms        [🔒 Read-only | Enable writes] │
│ ○ plc-line-1 │───────────────────────────────────────────────────────────│
│              │ [Data] Device  Diagnostics  Journal                       │
│ [+ New]      │ Saved reads   [ filter… ]                                 │
│              │  Device name   Holding registers 52–61        [Remove]    │
│              │  Voltages      Input registers 0–5            [Remove]    │
│              │ Table ( ) Coils ( ) Discrete inputs ( ) Input reg.        │
│              │       (•) Holding registers                               │
│              │ Start [ 40001     ] → holding register, address 0         │
│              │ Quantity [ 10 ]  Type [ uint16 ▾ ]  [ Read ]  [x] Poll 1s │
│              │ FC 03 Read Holding Registers · 1 request                  │
│              │                                                           │
│              │ Address (#)  Name        Value     Raw     Updated    Live│
│              │ 0 (#1)       Voltage L1  230.4 V   0x0900  12:01:05.2     │
│              │ 1 (#2)       Voltage L2  229.8 V   0x08FA  12:01:05.2     │
│              │ 2 (#3)       —           0         0x0000  12:01:05.2     │
│              │ …                                                         │
│              │ [Copy] [Export CSV] [Add to device]                      │
├──────────────┴───────────────────────────────────────────────────────────┤
│ 1 request in flight · last RTT 12 ms · 0 errors                          │
└──────────────────────────────────────────────────────────────────────────┘
```

## W4 Write review

```text
┌ Review write ───────────────────────────────────────────────┐
│ ⚠ This changes the device's behaviour.                       │
│                                                              │
│ Connection   plc-line-1 · 10.0.0.15:502 · unit 1             │
│ Target       Holding register, address 100 (#101) "Setpoint" │
│ Current      21.5 °C   (read 4 s ago)                        │
│ New          23.0 °C   → raw 0x00E6                          │
│ Function     FC 06 Write Single Register                     │
│                                                              │
│ Modbusly sends this once and reports if the result is        │
│ unknown.                                                     │
│                                       [ Cancel ]  [ Write ]  │
└──────────────────────────────────────────────────────────────┘
   initial focus: Cancel
```

## W5 Unknown write outcome

```text
┌──────────────────────────────────────────────────────────────────────────┐
│ ? Outcome unknown: the device may or may not have applied this write.    │
│   Setpoint (address 100) → 23.0 °C · no response within 2 s · 12:03:41   │
│   [ Read current value ]   [ Write again… ]   [ Dismiss ]   Details ▸    │
└──────────────────────────────────────────────────────────────────────────┘

Journal
 Time      Target            Old      New      FC  Outcome          Read-back
 12:03:41  HR 100 Setpoint   21.5 °C  23.0 °C  06  ? Unknown        —
 11:58:02  HR 101 Hysteresis 0.5      1.0      06  ✓ Confirmed      1.0 ✓
 11:57:30  Coil 4 Pump       off      on       05  ✕ Rejected (02)  —
```

## W6 Diagnostics: traffic log and frame inspector

```text
[Pause] [Clear] Filter [ all ▾ ] Search [        ]               [Export ▾]
 Time          Dir  TID   Unit FC  Summary                  RTT    Status
 12:01:05.210  →    0x0012 255 03  read HR 0, qty 10        —
 12:01:05.222  ←    0x0012 255 03  20 bytes                 12 ms  ✓
 12:01:06.210  →    0x0013 255 03  read HR 0, qty 10        —
 12:01:08.211  ×    0x0013      03  —                        —      Timeout
 12:01:08.480  ←    0x0013 255 03  20 bytes                 —      Late, discarded
───────────────────────────────────────────────────────────────────────────
Frame inspector · response 0x0012
 00 12  Transaction identifier  0x0012          TCP §3.1.3
 00 00  Protocol identifier     0 = Modbus      TCP §3.1.3
 00 17  Length                  23              TCP §3.1.3
 FF     Unit identifier         255             TCP §3.1.3
 03     Function code           Read Holding Registers   APP §6.3
 14     Byte count              20 (= 2 × 10 ✓) APP §6.3
 09 00 08 FA 00 00 …            values
```

## W7 Device editor

```text
Device  [ Energy meter EM-340          ]   Schema v1   [Export] [Save] [Connect]
Connection  10.0.0.15 · port 502 · unit 1 · timeouts 3 s / 2 s
Saved reads
 Label          Table      Start  Quantity
 Device name    Holding    52     10        [Remove]
 Voltages       Input      0      6         [Remove]
 ⚠ Saved read 3, quantity: one request reads at most 125 holding registers
[+ Add saved read]  [Import JSON]
```

## W8 Narrow viewport (320–767 px)

```text
┌──────────────────────────────┐
│ [☰] meter-hall-2   ✓ 12 ms   │
│ 🔒 Read-only  [Enable writes] │
│ [Data ▾]                      │
│ Table [Holding registers ▾]   │
│ Start [40001 ] → address 0    │
│ Qty [10]   [ Read ]           │
│ ┌──────────────────────────→  │  table scrolls horizontally
│ │0 (#1)  230.4 V  0x0900      │  inside its own region
│ └──────────────────────────   │
└──────────────────────────────┘
```

## W9 Connection lost

```text
┌──────────────────────────────────────────────────────────────────────────┐
│ ⚠ Connection lost: the device closed the connection at 12:07:12.         │
│   Values below are stale. Polling is paused.        [ Reconnect ]        │
└──────────────────────────────────────────────────────────────────────────┘
 Address  Value     Updated
 0 (#1)   230.4 V   🕒 stale · 12:07:11
```
