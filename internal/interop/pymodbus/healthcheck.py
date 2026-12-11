"""Readiness check of the PyModbus test server.

Healthy means the server answers a real Modbus TCP request with the fixture
value: Read Holding Registers (0x03) of address 65535 from the reference
unit. Built from raw bytes with the standard library, so the check does not
depend on PyModbus's client.
"""

import socket
import struct
import sys

from server import PORT, REFERENCE_UNIT, holding_register

ADDRESS = 0xFFFF
TIMEOUT = 2.0


def main():
    # MBAP: transaction 1, protocol 0, length 6, unit; PDU: 0x03, address,
    # quantity 1 (TCP §3.1.3, APP §6.3).
    request = struct.pack(">HHHBBHH", 1, 0, 6, REFERENCE_UNIT, 0x03, ADDRESS, 1)
    expected = struct.pack(
        ">HHHBBBH", 1, 0, 5, REFERENCE_UNIT, 0x03, 2, holding_register(ADDRESS)
    )
    with socket.create_connection(("127.0.0.1", PORT), timeout=TIMEOUT) as conn:
        conn.sendall(request)
        response = b""
        while len(response) < len(expected):
            chunk = conn.recv(len(expected) - len(response))
            if not chunk:
                break
            response += chunk
    if response != expected:
        print(f"unexpected response {response.hex()}, want {expected.hex()}")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
