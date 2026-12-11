"""Deterministic PyModbus server for Modbusly's interoperability tests.

Serves three devices with fixed contents on TCP port 5020 (docs/testing.md,
"Fixture"). The Go tests in internal/interop compute the expected
values with their own copy of the fixture functions below, so a value that
the server stores or encodes differently, or at another address, fails them.

Unit 1, reference: all four tables cover addresses 0-65535 with the fixture
values. Its holding registers are read-only, so the values the read tests
expect cannot change.

Unit 2, small: all four tables cover addresses 0-1023 with the fixture values
inverted, so that a request answered by the wrong device is detected.
Addresses from 1024 do not exist (exception 02). A request whose starting
address is 900 + code is answered with that exception code, for the codes in
FORCED_EXCEPTIONS; nothing is read or written.

Unit 3, scratch: like unit 1 but writable; the write tests use it.

Every other unit identifier has no device.

Read Device Identification (0x2B / 0x0E) answers with IDENTITY on every
unit: PyModbus 3.16.1 keeps one identity per server process and ignores
SimDevice.identity. The private objects are large enough that an extended
stream needs three transactions.
"""

import asyncio
import signal

import pymodbus
from pymodbus.constants import ExcCodes
from pymodbus.pdu.device import ModbusDeviceIdentification
from pymodbus.server import ModbusTcpServer
from pymodbus.simulator import DataType, SimData, SimDevice

PORT = 5020

REFERENCE_UNIT = 1
SMALL_UNIT = 2
SCRATCH_UNIT = 3

FULL_SIZE = 65536
# A multiple of 16: PyModbus pads bit tables to whole registers, and padding
# bits would be addressable.
SMALL_SIZE = 1024

FORCED_EXCEPTION_BASE = 900
FORCED_EXCEPTIONS = (0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x0A, 0x0B)

# Identification objects by object ID (APP §6.21): the basic objects
# 0x00-0x02, the regular objects 0x03-0x06 and three private objects of 120
# bytes each. PyModbus fills a response with at most 246 bytes of objects,
# so the extended stream is split before 0x80 and before 0x82.
IDENTITY = {
    0x00: "Modbusly interop",
    0x01: "PYMODBUS-FIXTURE",
    0x02: "3.16.1",
    0x03: "https://github.com/emanuel-sonnek/modbusly",
    0x04: "PyModbus test server",
    0x05: "interop fixture",
    0x06: "Modbusly docs/testing.md",
    0x80: "A" * 120,
    0x81: "B" * 120,
    0x82: "C" * 120,
}


# Fixture values as functions of the zero-based address. The bit patterns
# repeat every 21 and 55 items, never every 8, so a bit packed into the wrong
# position changes the result. Both register functions multiply by an odd
# number, so every address has a different value and a value read from a
# neighbouring address never matches.
def coil(address):
    return address % 3 == 0 or address % 7 == 2


def discrete_input(address):
    return address % 5 == 1 or address % 11 == 4


def holding_register(address):
    return (address * 7919 + 0x1234) % 0x10000


def input_register(address):
    return (address * 40503 + 0xBEEF) % 0x10000


def tables(size, inverted=False, readonly=False):
    """Return the four tables (coils, discrete inputs, holding registers,
    input registers) for addresses 0 to size - 1."""
    mask = 0xFFFF if inverted else 0

    def bits(value):
        return [value(a) != inverted for a in range(size)]

    def registers(value):
        return [value(a) ^ mask for a in range(size)]

    return (
        [SimData(0, values=bits(coil), datatype=DataType.BITS)],
        [SimData(0, values=bits(discrete_input), datatype=DataType.BITS)],
        [
            SimData(
                0,
                values=registers(holding_register),
                datatype=DataType.REGISTERS,
                readonly=readonly,
            )
        ],
        [SimData(0, values=registers(input_register), datatype=DataType.REGISTERS)],
    )


async def forced_exception(
    _function_code, _start_address, address, _count, _registers, _set_values
):
    """Answer requests starting at FORCED_EXCEPTION_BASE + code with code.

    PyModbus calls this after its own address checks and before it reads or
    writes; a returned code becomes the exception response.
    """
    code = address - FORCED_EXCEPTION_BASE
    if code in FORCED_EXCEPTIONS:
        return ExcCodes(code)
    return None


def devices():
    return [
        SimDevice(REFERENCE_UNIT, simdata=tables(FULL_SIZE, readonly=True)),
        SimDevice(
            SMALL_UNIT,
            simdata=tables(SMALL_SIZE, inverted=True),
            action=forced_exception,
        ),
        SimDevice(SCRATCH_UNIT, simdata=tables(FULL_SIZE)),
    ]


async def main():
    server = ModbusTcpServer(
        devices(),
        address=("0.0.0.0", PORT),
        identity=ModbusDeviceIdentification(info=IDENTITY),
    )
    loop = asyncio.get_running_loop()
    # As PID 1 in the container, the process gets no default SIGTERM
    # handling; stop at once instead of waiting for SIGKILL.
    for sig in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(sig, lambda: asyncio.ensure_future(server.shutdown()))
    print(f"PyModbus {pymodbus.__version__} listening on port {PORT}", flush=True)
    await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main())
