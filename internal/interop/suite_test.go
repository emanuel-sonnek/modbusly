//go:build interop_pymodbus || interop_libmodbus

package interop

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// The checks both suites run against their server; pymodbus_test.go and
// libmodbus_test.go call them from their own Test functions and add the
// checks that only apply to one server.

// Read tests: every value of the response is compared with the fixture at
// its address, for quantities from 1 to the maximum of APP §6.1–§6.4, at the
// lowest and highest addresses, on bit boundaries and off them.

func testReadBits(t *testing.T, srv testServer) {
	cases := []struct {
		unit uint8
		s    span
	}{
		{referenceUnit, span{0, 1}},
		{referenceUnit, span{1, 7}},
		{referenceUnit, span{8, 8}},
		{referenceUnit, span{3, 9}},
		{referenceUnit, span{0, 2000}},
		{referenceUnit, span{12345, 2000}},
		{referenceUnit, span{63536, 2000}},
		{referenceUnit, span{65535, 1}},
		{smallUnit, span{0, smallSize}},
		{smallUnit, span{smallSize - 10, 10}},
	}
	for _, tb := range bitTables {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s unit %d %v", tb.name, tc.unit, tc.s), func(t *testing.T) {
				c := srv.connect(t, tc.unit)
				checkValues(t, tc.s, tb.readSpan(t, c, tc.s), bitsOn(tc.unit, tb.fixture))
			})
		}
	}
}

func testReadRegisters(t *testing.T, srv testServer) {
	cases := []struct {
		unit uint8
		s    span
	}{
		{referenceUnit, span{0, 1}},
		{referenceUnit, span{1, 2}},
		{referenceUnit, span{0, 125}},
		{referenceUnit, span{32767, 125}},
		{referenceUnit, span{65411, 125}},
		{referenceUnit, span{65535, 1}},
		{smallUnit, span{0, 125}},
		{smallUnit, span{smallSize - 10, 10}},
	}
	for _, tb := range registerTables {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s unit %d %v", tb.name, tc.unit, tc.s), func(t *testing.T) {
				c := srv.connect(t, tc.unit)
				checkValues(t, tc.s, tb.readSpan(t, c, tc.s), registersOn(tc.unit, tb.fixture))
			})
		}
	}
}

// testReadBeyondDeviceRange: a range the device does not hold, in whole or
// in part, is answered with exception 02 (APP §7) and yields no values.
func testReadBeyondDeviceRange(t *testing.T, srv testServer) {
	for _, op := range readOperations() {
		for _, s := range []span{{smallSize, 1}, {smallSize - 1, 2}, {smallSize - 4, 10}, {65535, 1}} {
			t.Run(fmt.Sprintf("%s %v", op.name, s), func(t *testing.T) {
				c := srv.connect(t, smallUnit)
				n, err := op.read(t.Context(), c, uint16(s.first), uint16(s.count))
				checkException(t, err, op.function, modbus.IllegalDataAddress)
				if n != 0 {
					t.Errorf("%d values decoded from an exception response", n)
				}
			})
		}
	}
}

// Write tests: each write is checked by its acknowledgement and by a
// read-back on a second connection (checkWrite), at the lowest and highest
// addresses and for quantities from 1 to the maximum of APP §6.11, §6.12;
// Mask Write Register and Read/Write Multiple Registers follow below.

func testWriteSingleCoil(t *testing.T, srv testServer) {
	for _, address := range []uint16{0, 1, 15, 16, 30000, 65535} {
		t.Run(fmt.Sprintf("address %d", address), func(t *testing.T) {
			w, v := srv.connect(t, scratchUnit), srv.connect(t, scratchUnit)
			checkWrite(t, address, 1,
				func(s span) []bool { return coilTable.readSpan(t, v, s) },
				func(on bool) bool { return !on },
				func(values []bool) (client.WriteResult, error) {
					return w.WriteSingleCoil(t.Context(), address, values[0])
				},
				func(values []bool) modbus.PDU {
					// APP §6.5: ON is 0xFF00, OFF is 0x0000.
					value := uint16(0x0000)
					if values[0] {
						value = 0xFF00
					}
					return modbus.PDU{Function: modbus.WriteSingleCoil, Data: fields(address, value)}
				})
		})
	}
}

func testWriteSingleRegister(t *testing.T, srv testServer) {
	for _, address := range []uint16{0, 255, 256, 30000, 65535} {
		t.Run(fmt.Sprintf("address %d", address), func(t *testing.T) {
			w, v := srv.connect(t, scratchUnit), srv.connect(t, scratchUnit)
			checkWrite(t, address, 1,
				func(s span) []uint16 { return holdingTable.readSpan(t, v, s) },
				func(r uint16) uint16 { return ^r },
				func(values []uint16) (client.WriteResult, error) {
					return w.WriteSingleRegister(t.Context(), address, values[0])
				},
				func(values []uint16) modbus.PDU {
					return modbus.PDU{Function: modbus.WriteSingleRegister, Data: fields(address, values[0])}
				})
		})
	}
}

func testWriteMultipleCoils(t *testing.T, srv testServer) {
	cases := []struct {
		address uint16
		n       int
	}{{1000, 1}, {1010, 7}, {1020, 8}, {1030, 9}, {2000, 1968}, {63568, 1968}}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("address %d quantity %d", tc.address, tc.n), func(t *testing.T) {
			w, v := srv.connect(t, scratchUnit), srv.connect(t, scratchUnit)
			checkWrite(t, tc.address, tc.n,
				func(s span) []bool { return coilTable.readSpan(t, v, s) },
				func(on bool) bool { return !on },
				func(values []bool) (client.WriteResult, error) {
					return w.WriteMultipleCoils(t.Context(), tc.address, values)
				},
				func([]bool) modbus.PDU {
					return modbus.PDU{Function: modbus.WriteMultipleCoils, Data: fields(tc.address, uint16(tc.n))}
				})
		})
	}
}

func testWriteMultipleRegisters(t *testing.T, srv testServer) {
	cases := []struct {
		address uint16
		n       int
	}{{1000, 1}, {1010, 2}, {2000, 123}, {65413, 123}}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("address %d quantity %d", tc.address, tc.n), func(t *testing.T) {
			w, v := srv.connect(t, scratchUnit), srv.connect(t, scratchUnit)
			checkWrite(t, tc.address, tc.n,
				func(s span) []uint16 { return holdingTable.readSpan(t, v, s) },
				func(r uint16) uint16 { return ^r },
				func(values []uint16) (client.WriteResult, error) {
					return w.WriteMultipleRegisters(t.Context(), tc.address, values)
				},
				func([]uint16) modbus.PDU {
					return modbus.PDU{Function: modbus.WriteMultipleRegisters, Data: fields(tc.address, uint16(tc.n))}
				})
		})
	}
}

// Mask Write Register: each mask is applied to a register of the scratch
// unit and checked by its acknowledgement and by a read-back on a second
// connection against maskResult, an implementation of APP §6.16 separate
// from Modbusly's; then the register is restored with And_Mask 0x0000,
// which writes Or_Mask (APP §6.16, Note).

// maskResult computes the result of a mask write bit by bit: where
// And_Mask has a 1 the current bit stays, where it has a 0 the bit of
// Or_Mask is taken (APP §6.16).
func maskResult(current, andMask, orMask uint16) uint16 {
	var result uint16
	for bit := range 16 {
		m := uint16(1) << bit
		source := orMask
		if andMask&m != 0 {
			source = current
		}
		result |= source & m
	}
	return result
}

func testMaskWriteRegister(t *testing.T, srv testServer) {
	masks := []struct {
		name     string
		and, or  uint16
		changing bool // false: the mask leaves every register unchanged
	}{
		{"specification masks 0x00F2 0x0025", 0x00F2, 0x0025, true},
		{"And_Mask 0x0000 writes Or_Mask", 0x0000, 0x5AA5, true},
		{"Or_Mask 0x0000 clears outside And_Mask", 0x0FF0, 0x0000, true},
		{"low byte set", 0xFF00, 0x00FF, true},
		{"And_Mask 0xFFFF changes nothing", 0xFFFF, 0x1234, false},
	}
	for _, address := range []uint16{0, 4, 30000, 65535} {
		for _, mk := range masks {
			t.Run(fmt.Sprintf("address %d %s", address, mk.name), func(t *testing.T) {
				w, v := srv.connect(t, scratchUnit), srv.connect(t, scratchUnit)
				s := around(address, 1)
				before := holdingTable.readSpan(t, v, s)
				current := before[int(address)-s.first]
				result := maskResult(current, mk.and, mk.or)
				if (result != current) != mk.changing {
					t.Fatalf("test case: %#04x becomes %#04x, which contradicts changing = %v", current, result, mk.changing)
				}
				steps := []struct{ and, or, want uint16 }{
					{mk.and, mk.or, result},
					{0x0000, current, current},
				}
				for _, st := range steps {
					r, err := w.MaskWriteRegister(t.Context(), address, st.and, st.or)
					checkConfirmed(t, r, err, modbus.PDU{Function: modbus.MaskWriteRegister, Data: fields(address, st.and, st.or)})
					want := slices.Clone(before)
					want[int(address)-s.first] = st.want
					checkValues(t, s, holdingTable.readSpan(t, v, s), func(a int) uint16 { return want[a-s.first] })
				}
			})
		}
	}
}

// Read/Write Multiple Registers: the write range is written twice on the
// scratch unit, first with the complement of what it holds, then with the
// original values, as checkWrite does. After each request, the registers
// read must show the write where the ranges overlap and the fixture
// elsewhere, because the server writes before it reads (APP §6.17), and a
// read-back on a second connection must show the write range and its
// unchanged neighbours.
func testReadWriteMultipleRegisters(t *testing.T, srv testServer) {
	cases := []struct {
		name        string
		read, write span
	}{
		{"disjoint", span{1000, 5}, span{1100, 5}},
		{"read overlaps write", span{1995, 20}, span{2000, 10}},
		{"read inside write", span{2502, 3}, span{2500, 10}},
		{"identical at write maximum", span{3000, 121}, span{3000, 121}},
		{"read maximum at table end, write maximum at 0", span{65411, 125}, span{0, 121}},
		{"read maximum at 0, write maximum at table end", span{0, 125}, span{65415, 121}},
		{"last address", span{65535, 1}, span{65535, 1}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s read %v write %v", tc.name, tc.read, tc.write), func(t *testing.T) {
			w, v := srv.connect(t, scratchUnit), srv.connect(t, scratchUnit)
			ws := around(uint16(tc.write.first), tc.write.count)
			before := holdingTable.readSpan(t, v, ws)
			off := tc.write.first - ws.first
			original := slices.Clone(before[off : off+tc.write.count])
			changed := make([]uint16, len(original))
			for i, r := range original {
				changed[i] = ^r
			}
			for _, values := range [][]uint16{changed, original} {
				r, err := w.ReadWriteMultipleRegisters(t.Context(), uint16(tc.read.first), uint16(tc.read.count), uint16(tc.write.first), values)
				if err != nil || r.Outcome != client.OutcomeConfirmed {
					t.Fatalf("outcome %v, error %v; want confirmed", r.Outcome, err)
				}
				checkNoDeviations(t, r.Result)
				held := func(a int) uint16 {
					if i := a - tc.write.first; i >= 0 && i < len(values) {
						return values[i]
					}
					return holdingRegisterAt(a)
				}
				if len(r.Values) != tc.read.count {
					t.Fatalf("%d values read, want %d", len(r.Values), tc.read.count)
				}
				checkValues(t, tc.read, r.Values, held)
				checkValues(t, ws, holdingTable.readSpan(t, v, ws), held)
			}
		})
	}
}

// readWriteInvalidReadRange sends Read/Write Multiple Registers to the small
// unit with a valid write range (addresses 0–3) and a read range beyond the
// device (smallSize-2, 4 registers). It checks that the server answers
// exception 02, which Modbusly classifies as rejected without values, and
// reports whether the server performed the write all the same. APP Figure
// 27 checks both ranges before writing, so it must not have. If it did,
// the registers are restored.
func readWriteInvalidReadRange(t *testing.T, srv testServer) bool {
	t.Helper()
	w, v := srv.connect(t, smallUnit), srv.connect(t, smallUnit)
	s := span{0, 4}
	want := registersOn(smallUnit, holdingRegisterAt)
	checkValues(t, s, holdingTable.readSpan(t, v, s), want)
	values := make([]uint16, s.count)
	for i := range values {
		values[i] = ^want(i)
	}

	r, err := w.ReadWriteMultipleRegisters(t.Context(), smallSize-2, 4, 0, values)

	checkException(t, err, modbus.ReadWriteMultipleRegisters, modbus.IllegalDataAddress)
	if r.Outcome != client.OutcomeRejected || r.Values != nil {
		t.Errorf("outcome %v, values %v; want rejected without values", r.Outcome, r.Values)
	}
	after := holdingTable.readSpan(t, v, s)
	if !slices.Equal(after, values) {
		checkValues(t, s, after, want)
		return false
	}
	restore := make([]uint16, s.count)
	for i := range restore {
		restore[i] = want(i)
	}
	wr, err := w.WriteMultipleRegisters(t.Context(), 0, restore)
	checkConfirmed(t, wr, err, modbus.PDU{Function: modbus.WriteMultipleRegisters, Data: fields(0, uint16(s.count))})
	checkValues(t, s, holdingTable.readSpan(t, v, s), want)
	return true
}

// testWriteBeyondDeviceRange: a write to an address the device does not
// hold is rejected with exception 02, and a multiple write that only partly
// fits changes nothing.
func testWriteBeyondDeviceRange(t *testing.T, srv testServer) {
	for _, op := range writeOperations {
		address, n := uint16(smallSize), 1
		if op.multiple {
			address, n = smallSize-4, 8
		}
		t.Run(fmt.Sprintf("%s address %d quantity %d", op.name, address, n), func(t *testing.T) {
			w, v := srv.connect(t, smallUnit), srv.connect(t, smallUnit)
			r, err := op.write(t.Context(), w, address, n)
			checkException(t, err, op.function, modbus.IllegalDataAddress)
			if r.Outcome != client.OutcomeRejected {
				t.Errorf("outcome %v, want rejected", r.Outcome)
			}
			s := span{smallSize - 8, 8}
			checkValues(t, s, coilTable.readSpan(t, v, s), bitsOn(smallUnit, coilAt))
			checkValues(t, s, holdingTable.readSpan(t, v, s), registersOn(smallUnit, holdingRegisterAt))
		})
	}
	// Read/Write Multiple Registers with a valid read range and a write
	// range that only partly fits.
	t.Run("read/write multiple registers write range beyond the device", func(t *testing.T) {
		w, v := srv.connect(t, smallUnit), srv.connect(t, smallUnit)
		r, err := w.ReadWriteMultipleRegisters(t.Context(), 0, 4, smallSize-4, slices.Repeat([]uint16{0x5A5A}, 8))
		checkException(t, err, modbus.ReadWriteMultipleRegisters, modbus.IllegalDataAddress)
		if r.Outcome != client.OutcomeRejected || r.Values != nil {
			t.Errorf("outcome %v, values %v; want rejected without values", r.Outcome, r.Values)
		}
		s := span{smallSize - 8, 8}
		checkValues(t, s, holdingTable.readSpan(t, v, s), registersOn(smallUnit, holdingRegisterAt))
	})
}

// testWriteReadOnly: the write operations ops, sent to the reference unit,
// are rejected with exception 02, and coils and holding registers keep
// their values.
func testWriteReadOnly(t *testing.T, srv testServer, ops []writeOperation) {
	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			w, v := srv.connect(t, referenceUnit), srv.connect(t, referenceUnit)
			r, err := op.write(t.Context(), w, 100, 10)
			checkException(t, err, op.function, modbus.IllegalDataAddress)
			if r.Outcome != client.OutcomeRejected {
				t.Errorf("outcome %v, want rejected", r.Outcome)
			}
			s := span{99, 12}
			checkValues(t, s, coilTable.readSpan(t, v, s), coilAt)
			checkValues(t, s, holdingTable.readSpan(t, v, s), holdingRegisterAt)
		})
	}
}

// testExceptionCodes: exception responses that the server encodes for every
// implemented function code are decoded with their APP §7 names, and writes
// get the outcome of docs/compliance.md §7. The test servers raise them on
// request (forcedExceptionBase + code); 0x07 is not defined in APP §7.
func testExceptionCodes(t *testing.T, srv testServer) {
	cases := []struct {
		code    modbus.ExceptionCode
		name    string
		outcome client.WriteOutcome
	}{
		{0x03, "Illegal Data Value", client.OutcomeRejected},
		{0x04, "Server Device Failure", client.OutcomeUnknown},
		{0x05, "Acknowledge", client.OutcomeAccepted},
		{0x06, "Server Device Busy", client.OutcomeRejected},
		{0x07, "unknown exception code", client.OutcomeUnknown},
		{0x08, "Memory Parity Error", client.OutcomeUnknown},
		{0x0A, "Gateway Path Unavailable", client.OutcomeRejected},
		{0x0B, "Gateway Target Device Failed to Respond", client.OutcomeUnknown},
	}
	for _, tc := range cases {
		address := uint16(forcedExceptionBase) + uint16(tc.code)
		t.Run(fmt.Sprintf("exception 0x%02X", byte(tc.code)), func(t *testing.T) {
			c := srv.connect(t, smallUnit)
			if got := tc.code.String(); got != tc.name {
				t.Errorf("name %q, want %q", got, tc.name)
			}
			for _, op := range readOperations() {
				n, err := op.read(t.Context(), c, address, 1)
				checkException(t, err, op.function, tc.code)
				if n != 0 {
					t.Errorf("%s: %d values decoded from an exception response", op.name, n)
				}
			}
			for _, op := range writeOperations {
				r, err := op.write(t.Context(), c, address, 1)
				checkException(t, err, op.function, tc.code)
				if r.Outcome != tc.outcome {
					t.Errorf("%s: outcome %v, want %v", op.name, r.Outcome, tc.outcome)
				}
			}
		})
	}
}

// testUnitWithoutDevice: the server answers a unit identifier for which it
// has no device with exception code, for a read and for a write, whose
// outcome is then want.
func testUnitWithoutDevice(t *testing.T, srv testServer, code modbus.ExceptionCode, want client.WriteOutcome) {
	c := srv.connect(t, noDeviceUnit)
	_, err := c.ReadHoldingRegisters(t.Context(), 0, 1)
	checkException(t, err, modbus.ReadHoldingRegisters, code)
	r, err := c.WriteSingleRegister(t.Context(), 0, 1)
	checkException(t, err, modbus.WriteSingleRegister, code)
	if r.Outcome != want {
		t.Errorf("outcome %v, want %v", r.Outcome, want)
	}
}

// rawCase is a raw request and how a server answers it.
type rawCase struct {
	name     string
	req      modbus.PDU
	category modbus.FunctionCategory
	// resp is the expected response PDU, byte for byte.
	resp    []byte
	outcome client.WriteOutcome
	// kind is the expected protocol error kind for a response that is
	// not a valid answer, or nil.
	kind error
}

// testRawRequests sends each raw request once and checks that it reached
// the server as given (the response answers it), that the response is
// returned unchanged and classified as expected, and that the connection
// is usable afterwards.
func testRawRequests(t *testing.T, srv testServer, cases []rawCase) {
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s 0x%02X", tc.name, byte(tc.req.Function)), func(t *testing.T) {
			c := srv.connect(t, referenceUnit)

			r, err := c.RawRequest(t.Context(), tc.req, tc.category)

			if want := append([]byte{byte(tc.req.Function)}, tc.req.Data...); !slices.Equal(r.Request.PDU, want) {
				t.Errorf("request PDU % X, want % X", r.Request.PDU, want)
			}
			if !slices.Equal(r.Response.PDU, tc.resp) {
				t.Errorf("response PDU % X, want % X", r.Response.PDU, tc.resp)
			}
			if r.Outcome != tc.outcome || (err == nil) != (tc.outcome == client.OutcomeConfirmed) {
				t.Errorf("outcome %v, error %v; want %v", r.Outcome, err, tc.outcome)
			}
			var ee *modbus.ExceptionError
			switch {
			case tc.kind != nil:
				var pe *modbus.ProtocolError
				if !errors.As(err, &pe) || !errors.Is(err, tc.kind) {
					t.Errorf("error %v, want a protocol error of kind %v", err, tc.kind)
				}
			case len(tc.resp) == 2 && tc.resp[0]&0x80 != 0:
				if !errors.As(err, &ee) || ee.Code != modbus.ExceptionCode(tc.resp[1]) {
					t.Errorf("error %v, want exception 0x%02X", err, tc.resp[1])
				}
			}
			s := span{0, 1}
			checkValues(t, s, holdingTable.readSpan(t, c, s), holdingRegisterAt)
		})
	}
}
