//go:build interop_pymodbus

package interop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// pymodbus is the PyModbus test server in pymodbus/.
var pymodbus = testServer{
	name:       "PyModbus",
	addressEnv: "MODBUSLY_INTEROP_PYMODBUS_ADDR",
	script:     "scripts/interop-pymodbus.sh",
}

func TestPyModbus_readBits(t *testing.T)               { testReadBits(t, pymodbus) }
func TestPyModbus_readRegisters(t *testing.T)          { testReadRegisters(t, pymodbus) }
func TestPyModbus_readBeyondDeviceRange(t *testing.T)  { testReadBeyondDeviceRange(t, pymodbus) }
func TestPyModbus_writeSingleCoil(t *testing.T)        { testWriteSingleCoil(t, pymodbus) }
func TestPyModbus_writeSingleRegister(t *testing.T)    { testWriteSingleRegister(t, pymodbus) }
func TestPyModbus_writeMultipleCoils(t *testing.T)     { testWriteMultipleCoils(t, pymodbus) }
func TestPyModbus_writeMultipleRegisters(t *testing.T) { testWriteMultipleRegisters(t, pymodbus) }
func TestPyModbus_writeBeyondDeviceRange(t *testing.T) { testWriteBeyondDeviceRange(t, pymodbus) }
func TestPyModbus_exceptionCodes(t *testing.T)         { testExceptionCodes(t, pymodbus) }
func TestPyModbus_maskWriteRegister(t *testing.T)      { testMaskWriteRegister(t, pymodbus) }
func TestPyModbus_readWriteMultipleRegisters(t *testing.T) {
	testReadWriteMultipleRegisters(t, pymodbus)
}

// TestPyModbus_readWriteWritesBeforeCheckingTheReadRange records a
// deviation of PyModbus 3.16.1 from APP Figure 27: for Read/Write Multiple
// Registers it performs the write and only then finds the read range
// invalid, so it answers exception 02 after writing. Modbusly classifies
// exception 02 as rejected, as Figure 27 requires (docs/compliance.md §7);
// against PyModbus that is wrong for this one case (docs/testing.md).
func TestPyModbus_readWriteWritesBeforeCheckingTheReadRange(t *testing.T) {
	if !readWriteInvalidReadRange(t, pymodbus) {
		t.Error("the write was not performed; PyModbus now follows APP Figure 27, update docs/testing.md and docs/compliance.md")
	}
}

// TestPyModbus_writeReadOnlyRegisters: PyModbus rejects writes to read-only
// registers with exception 02, and they keep their values. PyModbus 3.16.1
// applies the read-only flag only to registers, so coils are not tested.
func TestPyModbus_writeReadOnlyRegisters(t *testing.T) {
	var ops []writeOperation
	for _, op := range writeOperations {
		switch op.function {
		case modbus.WriteSingleRegister, modbus.WriteMultipleRegisters, modbus.MaskWriteRegister, modbus.ReadWriteMultipleRegisters:
			ops = append(ops, op)
		}
	}
	testWriteReadOnly(t, pymodbus, ops)
}

// TestPyModbus_unitWithoutDevice records how PyModbus 3.16.1 answers a unit
// identifier for which it has no device: with exception 04, because its
// device lookup fails internally (docs/testing.md).
func TestPyModbus_unitWithoutDevice(t *testing.T) {
	testUnitWithoutDevice(t, pymodbus, modbus.ServerDeviceFailure, client.OutcomeUnknown)
}

// TestPyModbus_unsupportedFunctionCode records a deviation of PyModbus
// 3.16.1: it answers a function code it does not implement with function
// code 0x80 instead of the request code + 0x80 (APP §7). Modbusly reports
// that as a protocol error, since 0x80 answers no request (APP §4.1, TCP
// §4.4.1.3), and keeps the connection open.
func TestPyModbus_unsupportedFunctionCode(t *testing.T) {
	c := pymodbus.connect(t, referenceUnit)
	const userDefined = modbus.FunctionCode(0x41)
	r, err := c.Do(t.Context(), modbus.PDU{Function: userDefined})
	var te *client.TransactionError
	if !errors.As(err, &te) || !te.Sent || !errors.Is(err, modbus.ErrFunctionCode) {
		t.Fatalf("error %v, want a protocol error of kind modbus.ErrFunctionCode for a sent request", err)
	}
	if want := []byte{0x80, 0x01}; !bytes.Equal(r.Response.PDU, want) {
		t.Errorf("response PDU % X, want % X", r.Response.PDU, want)
	}
	s := span{0, 1}
	checkValues(t, s, holdingTable.readSpan(t, c, s), holdingRegisterAt)
}

// pymodbusDummyRecord is what PyModbus 3.16.1 returns for every Read File
// Record sub-request, whatever record length it asks for: the 20 ASCII
// bytes "SERVER DUMMY RECORD.", 10 registers. PyModbus 3.16.1 has no file
// or FIFO storage (pymodbus/pdu/file_message.py): it answers Write File
// Record with an echo and Read FIFO Queue with the fixed values 0, 1, 2, 3.
// The file record and FIFO tests therefore show that both sides encode and
// parse the frames alike, not that data is stored (docs/testing.md).
var pymodbusDummyRecord = func() []uint16 {
	b := []byte("SERVER DUMMY RECORD.")
	v := make([]uint16, len(b)/2)
	for i := range v {
		v[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return v
}()

// TestPyModbus_readFileRecord: PyModbus parses Modbusly's sub-requests, one
// sub-response per sub-request in order, and Modbusly decodes its
// sub-responses. Ranges of 10 records match the dummy record; 11 of them
// are the most that fit the 245-byte response.
func TestPyModbus_readFileRecord(t *testing.T) {
	var eleven []modbus.FileRecordRange
	for i := range 11 {
		eleven = append(eleven, modbus.FileRecordRange{File: uint16(1 + i), Record: uint16(900 * i), Length: 10})
	}
	cases := []struct {
		name   string
		ranges []modbus.FileRecordRange
	}{
		{"one range", []modbus.FileRecordRange{{File: 4, Record: 1, Length: 10}}},
		{"eleven ranges in different files", eleven},
		{"file 0xFFFF up to the last record", []modbus.FileRecordRange{{File: 0xFFFF, Record: 9990, Length: 10}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := pymodbus.connect(t, referenceUnit)

			r, err := c.ReadFileRecord(t.Context(), tc.ranges)

			if err != nil {
				t.Fatalf("ReadFileRecord: %v", err)
			}
			if len(r.Records) != len(tc.ranges) {
				t.Fatalf("%d sub-responses for %d sub-requests", len(r.Records), len(tc.ranges))
			}
			for i, rec := range r.Records {
				if !slices.Equal(rec, pymodbusDummyRecord) {
					t.Errorf("sub-response %d: %#04x, want the dummy record %#04x", i+1, rec, pymodbusDummyRecord)
				}
			}
			checkNoDeviations(t, r.Result)
		})
	}
}

// TestPyModbus_readFileRecordIgnoresTheRecordLength records that PyModbus
// 3.16.1 answers a range of 2 records with its 10-record dummy. Modbusly
// rejects that sub-response as a protocol error and keeps the connection.
func TestPyModbus_readFileRecordIgnoresTheRecordLength(t *testing.T) {
	c := pymodbus.connect(t, referenceUnit)

	r, err := c.ReadFileRecord(t.Context(), []modbus.FileRecordRange{{File: 1, Record: 0, Length: 2}})

	var te *client.TransactionError
	if !errors.As(err, &te) || !te.Sent || !errors.Is(err, modbus.ErrByteCount) || r.Records != nil {
		t.Fatalf("error %v, records %v; want a protocol error of kind modbus.ErrByteCount and no records", err, r.Records)
	}
	s := span{0, 1}
	checkValues(t, s, holdingTable.readSpan(t, c, s), holdingRegisterAt)
}

// TestPyModbus_writeFileRecord: PyModbus parses Modbusly's sub-requests and
// echoes them re-encoded; the echo equals the request byte for byte, so
// the write is confirmed. PyModbus stores nothing, so there is no
// read-back.
func TestPyModbus_writeFileRecord(t *testing.T) {
	values := func(n int, seed uint16) []uint16 {
		v := make([]uint16, n)
		for i := range v {
			v[i] = seed ^ uint16(i*0x0101)
		}
		return v
	}
	var many []modbus.FileRecordData
	for i := range 27 {
		many = append(many, modbus.FileRecordData{File: uint16(1 + i), Record: uint16(300 * i), Values: values(1, uint16(i))})
	}
	cases := []struct {
		name    string
		records []modbus.FileRecordData
	}{
		{"the APP §6.15 example", []modbus.FileRecordData{{File: 4, Record: 7, Values: []uint16{0x06AF, 0x04BE, 0x100D}}}},
		{"122 records, the largest sub-request", []modbus.FileRecordData{{File: 0xFFFF, Record: 9878, Values: values(122, 0xA55A)}}},
		{"27 sub-requests, the most that fit", many},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := pymodbus.connect(t, scratchUnit)

			r, err := c.WriteFileRecord(t.Context(), tc.records)

			checkConfirmed(t, r, err, modbus.PDU{Function: modbus.WriteFileRecord, Data: r.Request.PDU[1:]})
		})
	}
}

// TestPyModbus_readFIFOQueue: PyModbus answers with its fixed queue 0, 1,
// 2, 3 for every pointer address, which Modbusly decodes.
func TestPyModbus_readFIFOQueue(t *testing.T) {
	for _, address := range []uint16{0, 0x04DE, 0xFFFF} {
		t.Run(fmt.Sprintf("pointer address %d", address), func(t *testing.T) {
			c := pymodbus.connect(t, referenceUnit)

			r, err := c.ReadFIFOQueue(t.Context(), address)

			if want := []uint16{0, 1, 2, 3}; err != nil || !slices.Equal(r.Values, want) {
				t.Fatalf("ReadFIFOQueue = %v, %v; want %v", r.Values, err, want)
			}
			if want := []byte{0x18, byte(address >> 8), byte(address)}; !bytes.Equal(r.Request.PDU, want) {
				t.Errorf("request PDU % X, want % X", r.Request.PDU, want)
			}
			checkNoDeviations(t, r.Result)
		})
	}
}

// pymodbusIdentity is the server's IDENTITY in pymodbus/server.py: the
// identification objects by object ID.
var pymodbusIdentity = map[uint8]string{
	0x00: "Modbusly interop",
	0x01: "PYMODBUS-FIXTURE",
	0x02: "3.16.1",
	0x03: "https://github.com/emanuel-sonnek/modbusly",
	0x04: "PyModbus test server",
	0x05: "interop fixture",
	0x06: "Modbusly docs/testing.md",
	0x80: strings.Repeat("A", 120),
	0x81: strings.Repeat("B", 120),
	0x82: strings.Repeat("C", 120),
}

// identityObjects returns the objects of pymodbusIdentity with the given
// IDs, in that order.
func identityObjects(ids ...uint8) []modbus.DeviceObject {
	objs := make([]modbus.DeviceObject, len(ids))
	for i, id := range ids {
		objs[i] = modbus.DeviceObject{ID: id, Value: []byte(pymodbusIdentity[id])}
	}
	return objs
}

// TestPyModbus_readDeviceIdentification: the three stream access codes
// (APP §6.21). PyModbus reports conformity level 0x83 and fills a response
// with at most 246 bytes of objects, so the extended stream takes three
// transactions, continued at the next object IDs it names.
func TestPyModbus_readDeviceIdentification(t *testing.T) {
	cases := []struct {
		code      modbus.ReadDeviceIDCode
		objects   []modbus.DeviceObject
		requested []uint8
	}{
		{modbus.ReadDeviceIDBasic, identityObjects(0, 1, 2), []uint8{0x00}},
		{modbus.ReadDeviceIDRegular, identityObjects(0, 1, 2, 3, 4, 5, 6), []uint8{0x00}},
		{modbus.ReadDeviceIDExtended, identityObjects(0, 1, 2, 3, 4, 5, 6, 0x80, 0x81, 0x82), []uint8{0x00, 0x80, 0x82}},
	}
	for _, tc := range cases {
		t.Run(tc.code.String(), func(t *testing.T) {
			c := pymodbus.connect(t, referenceUnit)

			r, err := c.ReadDeviceIdentification(t.Context(), tc.code)

			if err != nil {
				t.Fatalf("ReadDeviceIdentification: %v", err)
			}
			if !slices.EqualFunc(r.Objects, tc.objects, func(a, b modbus.DeviceObject) bool { return a.ID == b.ID && bytes.Equal(a.Value, b.Value) }) {
				t.Errorf("objects %q, want %q", r.Objects, tc.objects)
			}
			if r.Conformity != 0x83 {
				t.Errorf("conformity level %v, want 0x83", r.Conformity)
			}
			var requested []uint8
			for _, tr := range r.Transactions {
				requested = append(requested, tr.Request.PDU[3])
				checkNoDeviations(t, tr)
			}
			if !slices.Equal(requested, tc.requested) {
				t.Errorf("requested object IDs %#02x, want %#02x", requested, tc.requested)
			}
		})
	}
}

// TestPyModbus_readDeviceIdentificationObject: individual access (APP
// §6.21, code 04) returns exactly the requested object; an object the
// server does not have, and every reserved object 0x07–0x7F, is exception
// 02.
func TestPyModbus_readDeviceIdentificationObject(t *testing.T) {
	c := pymodbus.connect(t, referenceUnit)
	for _, id := range []uint8{0x00, 0x02, 0x04, 0x06, 0x80, 0x82} {
		t.Run(fmt.Sprintf("object 0x%02X", id), func(t *testing.T) {
			r, err := c.ReadDeviceIdentificationObject(t.Context(), id)
			if err != nil || r.Object == nil {
				t.Fatalf("ReadDeviceIdentificationObject: %v", err)
			}
			if r.Object.ID != id || string(r.Object.Value) != pymodbusIdentity[id] || r.Conformity != 0x83 {
				t.Errorf("object %#02x %q, conformity %v", r.Object.ID, r.Object.Value, r.Conformity)
			}
			checkNoDeviations(t, r.Result)
		})
	}
	for _, id := range []uint8{0x07, 0x7F, 0x83, 0xFF} {
		t.Run(fmt.Sprintf("missing object 0x%02X", id), func(t *testing.T) {
			r, err := c.ReadDeviceIdentificationObject(t.Context(), id)
			checkException(t, err, modbus.EncapsulatedInterfaceTransport, modbus.IllegalDataAddress)
			if r.Object != nil {
				t.Errorf("object %v returned with an exception", r.Object)
			}
		})
	}
}

// TestPyModbus_rawRequests: raw requests of every category reach PyModbus
// unchanged, and its answers are returned as they are. PyModbus 3.16.1
// implements the serial-line-only codes 0x07, 0x08, 0x0B, 0x0C and 0x11 on
// TCP, answers the reserved Diagnostics sub-function 19 like a defined one,
// and answers codes it does not implement with function code 0x80, which
// answers no request (the deviation of TestPyModbus_unsupportedFunctionCode).
// For 0x2B it answers MEI type 13, CANopen General Reference, and the
// reserved MEI type 15 with exception 01, Read Device ID code 05 with
// exception 03 as APP §6.21 requires, but code 00 with exception 04
// (docs/testing.md).
func TestPyModbus_rawRequests(t *testing.T) {
	serverID := []byte{0x11, 0x29}
	serverID = append(serverID, "Modbusly interop-PYMODBUS-FIXTURE-3.16.1"...)
	serverID = append(serverID, 0xFF)
	confirmed, rejected, unknown := client.OutcomeConfirmed, client.OutcomeRejected, client.OutcomeUnknown
	testRawRequests(t, pymodbus, []rawCase{
		{"Read Device ID code 05", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x05, 0x00}}, modbus.CategoryPublic, []byte{0xAB, 0x03}, rejected, nil},
		{"Read Device ID code 00", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x00, 0x00}}, modbus.CategoryPublic, []byte{0xAB, 0x04}, unknown, nil},
		{"Read Device Identification individual object 0x04", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x04, 0x04}}, modbus.CategoryPublic,
			append([]byte{0x2B, 0x0E, 0x04, 0x83, 0x00, 0x00, 0x01, 0x04, 0x14}, pymodbusIdentity[0x04]...), confirmed, nil},
		{"CANopen General Reference", modbus.PDU{Function: 0x2B, Data: []byte{0x0D, 0x00, 0x01}}, modbus.CategoryPublic, []byte{0xAB, 0x01}, rejected, nil},
		{"reserved MEI type 15", modbus.PDU{Function: 0x2B, Data: []byte{0x0F}}, modbus.CategoryReserved, []byte{0xAB, 0x01}, rejected, nil},
		{"serial line only: Read Exception Status", modbus.PDU{Function: 0x07}, modbus.CategorySerialLineOnly, []byte{0x07, 0x00}, confirmed, nil},
		{"serial line only: Diagnostics Return Query Data", modbus.PDU{Function: 0x08, Data: []byte{0x00, 0x00, 0xA5, 0x37}}, modbus.CategorySerialLineOnly,
			[]byte{0x08, 0x00, 0x00, 0xA5, 0x37}, confirmed, nil},
		{"reserved Diagnostics sub-function 19", modbus.PDU{Function: 0x08, Data: []byte{0x00, 0x13, 0x00, 0x00}}, modbus.CategoryReserved,
			[]byte{0x08, 0x00, 0x13, 0x00, 0x00}, confirmed, nil},
		{"serial line only: Get Comm Event Counter", modbus.PDU{Function: 0x0B}, modbus.CategorySerialLineOnly, []byte{0x0B, 0x00, 0x00, 0x00, 0x00}, confirmed, nil},
		{"serial line only: Get Comm Event Log", modbus.PDU{Function: 0x0C}, modbus.CategorySerialLineOnly, []byte{0x0C, 0x06, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, confirmed, nil},
		{"serial line only: Report Server ID", modbus.PDU{Function: 0x11}, modbus.CategorySerialLineOnly, serverID, confirmed, nil},
		{"user-defined", modbus.PDU{Function: 0x41, Data: []byte{0x01}}, modbus.CategoryUserDefined, []byte{0x80, 0x01}, unknown, modbus.ErrFunctionCode},
		{"reserved", modbus.PDU{Function: 0x5A}, modbus.CategoryReserved, []byte{0x80, 0x01}, unknown, modbus.ErrFunctionCode},
		{"unassigned", modbus.PDU{Function: 0x7C}, modbus.CategoryUnassigned, []byte{0x80, 0x01}, unknown, modbus.ErrFunctionCode},
	})
}
