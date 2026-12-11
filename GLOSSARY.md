# Modbusly

Modbusly is a graphical Modbus TCP client for diagnosing devices: connecting to them, reading and writing their data, and inspecting the exchanged frames.

## Modbus protocol

**Client**:
The party that sends requests; Modbusly is always the client.
_Avoid_: master

**Server**:
A Modbus device or gateway that answers requests.
_Avoid_: slave, PLC (a PLC is one kind of server)

**Unit identifier**:
The one-byte field that selects a device behind a gateway; meaningless for a server addressed directly by its IP address.
_Avoid_: slave address, slave ID, station number

**Data table**:
One of the four primary tables of the Modbus data model: coils, discrete inputs, input registers, holding registers.
_Avoid_: memory area, register type

**Coil**:
A single read-write bit.
_Avoid_: output bit, digital output

**Discrete input**:
A single read-only bit.
_Avoid_: input bit, digital input, input status

**Input register**:
A read-only 16-bit word.

**Holding register**:
A read-write 16-bit word.
_Avoid_: output register

**Address**:
The zero-based index (0–65535) of an item within a data table, as carried in the PDU.
_Avoid_: offset, register number

**Number**:
The one-based position of an item within a data table (address + 1), as many device manuals list it.
_Avoid_: address

**Legacy reference**:
A device-manual notation such as `40001` whose leading digit names the data table and whose remaining digits give the number; not part of the specification.
_Avoid_: Modbus address, register address

**File**:
A numbered collection of records (file number 1–65535), read and written with the file record function codes; separate from the four data tables.

**Record**:
One 16-bit register within a file, addressed by its record number 0–9999.
_Avoid_: file register, file address

**FIFO queue**:
A first-in-first-out queue of up to 31 registers in a device, read with Read FIFO Queue through the address of its pointer register; reading does not remove the queued values.

**Function code**:
The PDU byte that names the requested action.
_Avoid_: command, opcode

**Function category**:
The class a request belongs to by its function code, sub-function code or MEI type: public (defined for Modbus TCP), serial line only, user-defined, reserved or unassigned. It refines the specification's three categories (public, user-defined, reserved) and decides whether Modbusly offers the request as a standard operation or only as a raw request.

**Sub-function code**:
The field that selects one of several actions within a function code (for example within Diagnostics).

**MEI type**:
The byte that selects the interface tunnelled through function code 43 (Encapsulated Interface Transport).

**Identification object**:
One item of a device's identification, read with Read Device Identification (function code 43, MEI type 14) and named by an object ID: 0x00–0x02 (vendor name, product code, revision) are mandatory, 0x03–0x7F optional, 0x80–0xFF product-specific.
_Avoid_: device info register

**Conformity level**:
The identification category a device supports (basic, regular or extended) and whether it allows reading single identification objects, as it reports in every Read Device Identification response.

**PDU**:
Function code plus data, independent of the transport.

**ADU**:
The complete frame on the wire: for Modbus TCP, the MBAP header plus the PDU.
_Avoid_: packet, telegram

**Transaction**:
One request together with the response that answers it, paired by the transaction identifier.

**Exception response**:
A response whose function code has the high bit set, carrying an exception code instead of data.
_Avoid_: error frame, NAK

**Exception code**:
The byte in an exception response that states why the server did not perform the request.

## Modbusly

**Connection**:
Modbusly's TCP connection to one server endpoint (host and port) together with its settings.
_Avoid_: session, link, channel

**Connection name**:
An optional label the user gives a connection, shown instead of `host:port`; it changes nothing on the wire.
_Avoid_: alias, tag

**Recent connection**:
The settings of a connection that recently reached the connected state in a session, offered on the start screen; kept in memory only and forgotten when the session ends, never saved to disk.
_Avoid_: history (that is the operation history), favourite

**Session**:
An authenticated browser session of the Modbusly UI; it owns its connections.
_Avoid_: login, connection

**Launch token**:
The secret printed at startup that a browser exchanges for a session.
_Avoid_: password, API key

**Exposure**:
Making the Modbusly UI reachable from other machines by listening on a non-loopback address.

**Write mode**:
The per-connection setting that is either read-only or writes enabled.
_Avoid_: edit mode, safe mode

**Write outcome**:
What Modbusly knows about a write attempt: not sent, confirmed, rejected, accepted, or unknown.

**Unknown outcome**:
A write outcome where Modbusly cannot tell whether the server applied the write.
_Avoid_: failed write, timeout

**Raw request**:
An expert request whose function code and data the user supplies and Modbusly sends unchanged in one transaction, without interpreting the response. It is sent only under the function category the user confirmed and is treated as a write.
_Avoid_: custom frame, free request

**Write review**:
The confirmation dialog that shows a write's connection, unit identifier, addresses, current and new values and function code before it is sent; a write is sent only from it.
_Avoid_: confirmation popup, preview

**Read-back**:
A read issued after a write to see the value the server now holds.
_Avoid_: verify write

**Request identifier**:
The client-generated identifier of one user action that writes; a write submitted again with the same request identifier returns the recorded write outcome instead of being sent again.
_Avoid_: transaction identifier (that is the MBAP field), idempotency key

**Write journal**:
The chronological record of every write attempt and its write outcome within a session.
_Avoid_: history, audit log

**Poll**:
A read that repeats at a fixed interval until stopped. Modbusly polls from the page, one read at a time: a read is sent only after the previous one answered, and an interval that passes meanwhile is a skipped cycle.
_Avoid_: scan, refresh, subscription, monitor

**Skipped cycle**:
An interval of a poll at which no read was sent because the previous read had not been answered yet; counted, never made up later.
_Avoid_: dropped poll, missed request

**Scan**:
A user-started sweep of reads across unit identifiers or addresses to discover what a server answers.
_Avoid_: poll, probe

**Stale value**:
A displayed value that is older than its poll promised, that was read before the connection was lost, that the latest read did not replace because it failed, or that a later write to its address may have changed.

**Device**:
A saved set of connection settings and saved reads for one server, stored only when the user saves it; it never enables writes. A connection opened with a device copies its settings.
_Avoid_: profile, device profile, template, configuration

**Saved read**:
A read request saved in a device under a label the user gives it, such as "Device name": data table, start address and quantity, sent again with one action. It only reads.
_Avoid_: point, tag, preset, bookmark

**Data type**:
How one or more registers are interpreted, for example unsigned 16-bit or 32-bit float.
_Avoid_: format

**Word order**:
The order in which the registers of a multi-register data type are combined.
_Avoid_: endianness, byte swap

**Byte order**:
The order in which the two bytes of a register are read as characters of text: high byte first, as the register is sent, or low byte first.
_Avoid_: endianness, byte swap

**Traffic log**:
The record of ADUs sent and received on a connection, with timing.
_Avoid_: sniffer, capture

**Operation history**:
The bounded, in-memory record of the operations on one connection: reads, writes, device identifications, connection attempts and connection losses, each with its timing and result, and with its frames while protocol tracing is on. Unlike the write journal, it covers every operation and drops its oldest entries; unlike a traffic log, it has one entry per operation, not per ADU.
_Avoid_: log, journal

**Protocol tracing**:
Keeping the frames (request and response ADUs) of each operation in the operation history; off by default and switched per connection.
_Avoid_: sniffing, capture, debug mode

**Frame inspector**:
The view that shows the frames of one operation field by field, each field with its bytes, meaning and specification section.
_Avoid_: packet viewer, decoder

**Protocol error**:
A response that violates the specification so that it cannot be decoded.
_Avoid_: invalid frame

**Protocol deviation**:
A response that differs from the specification in a way that still allows decoding, such as non-zero padding bits.
_Avoid_: warning
