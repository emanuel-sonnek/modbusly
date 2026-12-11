//go:build interop_libmodbus

package interop

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// libmodbus is the libmodbus test server in libmodbus/.
var libmodbus = testServer{
	name:       "libmodbus",
	addressEnv: "MODBUSLY_INTEROP_LIBMODBUS_ADDR",
	script:     "scripts/interop-libmodbus.sh",
}

func TestLibmodbus_readBits(t *testing.T)               { testReadBits(t, libmodbus) }
func TestLibmodbus_readRegisters(t *testing.T)          { testReadRegisters(t, libmodbus) }
func TestLibmodbus_readBeyondDeviceRange(t *testing.T)  { testReadBeyondDeviceRange(t, libmodbus) }
func TestLibmodbus_writeSingleCoil(t *testing.T)        { testWriteSingleCoil(t, libmodbus) }
func TestLibmodbus_writeSingleRegister(t *testing.T)    { testWriteSingleRegister(t, libmodbus) }
func TestLibmodbus_writeMultipleCoils(t *testing.T)     { testWriteMultipleCoils(t, libmodbus) }
func TestLibmodbus_writeMultipleRegisters(t *testing.T) { testWriteMultipleRegisters(t, libmodbus) }
func TestLibmodbus_writeBeyondDeviceRange(t *testing.T) { testWriteBeyondDeviceRange(t, libmodbus) }
func TestLibmodbus_exceptionCodes(t *testing.T)         { testExceptionCodes(t, libmodbus) }
func TestLibmodbus_maskWriteRegister(t *testing.T)      { testMaskWriteRegister(t, libmodbus) }
func TestLibmodbus_readWriteMultipleRegisters(t *testing.T) {
	testReadWriteMultipleRegisters(t, libmodbus)
}

// TestLibmodbus_readWriteChecksBothRangesBeforeWriting: libmodbus checks
// the read and the write range of Read/Write Multiple Registers before it
// writes (APP Figure 27), so exception 02 means nothing was written.
func TestLibmodbus_readWriteChecksBothRangesBeforeWriting(t *testing.T) {
	if readWriteInvalidReadRange(t, libmodbus) {
		t.Error("the write was performed although the server answered exception 02")
	}
}

// TestLibmodbus_writeReadOnlyDevice: the test server answers every write to
// the reference unit with exception 02 before libmodbus sees it, so coils
// and holding registers keep their values.
func TestLibmodbus_writeReadOnlyDevice(t *testing.T) {
	testWriteReadOnly(t, libmodbus, writeOperations)
}

// TestLibmodbus_unitWithoutDevice: the test server answers a unit
// identifier without a device with exception 0x0B, which libmodbus encodes
// (modbus_reply_exception); a write is then unknown (compliance §7).
func TestLibmodbus_unitWithoutDevice(t *testing.T) {
	testUnitWithoutDevice(t, libmodbus, modbus.GatewayTargetDeviceFailedToRespond, client.OutcomeUnknown)
}

// TestLibmodbus_unsupportedFunctionCode: libmodbus answers a function code
// it does not implement with exception 01 Illegal Function, as request code
// + 0x80 (APP §7, test S6). Client.Do returns the exception response as is,
// without an error, since it implements no function code itself. The
// connection stays in step: libmodbus discards the rest of the request
// (modbus_flush), and the next request on the connection is answered
// correctly.
func TestLibmodbus_unsupportedFunctionCode(t *testing.T) {
	cases := []struct {
		name string
		req  modbus.PDU
	}{
		// Serial line only (APP §6.7); libmodbus 3.2.0 rejects it explicitly.
		{"read exception status", modbus.PDU{Function: 0x07}},
		// Read Device Identification, basic stream, object 0 (APP §6.21).
		{"read device identification", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x01, 0x00}}},
		// Read File Record, one sub-request (APP §6.14).
		{"read file record", modbus.PDU{Function: 0x14, Data: []byte{0x07, 0x06, 0x00, 0x01, 0x00, 0x00, 0x00, 0x02}}},
		// User-defined function code (APP §5).
		{"user-defined", modbus.PDU{Function: 0x41}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s 0x%02X", tc.name, byte(tc.req.Function)), func(t *testing.T) {
			c := libmodbus.connect(t, referenceUnit)
			r, err := c.Do(t.Context(), tc.req)
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			want := modbus.PDU{Function: tc.req.Function | 0x80, Data: []byte{byte(modbus.IllegalFunction)}}
			if r.PDU.Function != want.Function || !bytes.Equal(r.PDU.Data, want.Data) {
				t.Fatalf("response 0x%02X % X, want 0x%02X % X", byte(r.PDU.Function), r.PDU.Data, byte(want.Function), want.Data)
			}
			if got := modbus.ExceptionCode(r.PDU.Data[0]).String(); got != "Illegal Function" {
				t.Errorf("exception name %q, want %q", got, "Illegal Function")
			}
			checkNoDeviations(t, r)
			s := span{0, 1}
			checkValues(t, s, holdingTable.readSpan(t, c, s), holdingRegisterAt)
		})
	}
}

// TestLibmodbus_fileRecordAndFIFOUnsupported: libmodbus 3.2.0 implements
// neither the file record function codes nor Read FIFO Queue and answers
// each with exception 01 (APP §7, test S6). Through the typed methods, the
// exception is decoded, yields no values, and classifies Write File Record
// as rejected; the connection stays usable.
func TestLibmodbus_fileRecordAndFIFOUnsupported(t *testing.T) {
	cases := []struct {
		name string
		fc   modbus.FunctionCode
		call func(c *client.Client) (client.Result, bool, error)
	}{
		{"read file record", modbus.ReadFileRecord, func(c *client.Client) (client.Result, bool, error) {
			r, err := c.ReadFileRecord(t.Context(), []modbus.FileRecordRange{{File: 4, Record: 1, Length: 2}, {File: 3, Record: 9, Length: 2}})
			return r.Result, r.Records != nil, err
		}},
		{"write file record", modbus.WriteFileRecord, func(c *client.Client) (client.Result, bool, error) {
			r, err := c.WriteFileRecord(t.Context(), []modbus.FileRecordData{{File: 4, Record: 7, Values: []uint16{0x06AF, 0x04BE, 0x100D}}})
			if r.Outcome != client.OutcomeRejected {
				t.Errorf("outcome %v, want rejected", r.Outcome)
			}
			return r.Result, false, err
		}},
		{"read FIFO queue", modbus.ReadFIFOQueue, func(c *client.Client) (client.Result, bool, error) {
			r, err := c.ReadFIFOQueue(t.Context(), 0x04DE)
			return r.Result, r.Values != nil, err
		}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s 0x%02X", tc.name, byte(tc.fc)), func(t *testing.T) {
			// The reference unit is write-protected only for the codes
			// libmodbus implements; 0x15 reaches modbus_reply.
			c := libmodbus.connect(t, referenceUnit)

			r, values, err := tc.call(c)

			checkException(t, err, tc.fc, modbus.IllegalFunction)
			if values {
				t.Error("values returned together with an exception")
			}
			if want := []byte{byte(tc.fc) | 0x80, 0x01}; !bytes.Equal(r.Response.PDU, want) {
				t.Errorf("response PDU % X, want % X", r.Response.PDU, want)
			}
			s := span{0, 1}
			checkValues(t, s, holdingTable.readSpan(t, c, s), holdingRegisterAt)
		})
	}
}

// TestLibmodbus_deviceIdentificationUnsupported: libmodbus 3.2.0 does not
// implement 0x2B and answers every MEI type with exception 01 (test S6).
// Through the typed methods the stream ends after its first transaction
// and no object is returned.
func TestLibmodbus_deviceIdentificationUnsupported(t *testing.T) {
	c := libmodbus.connect(t, referenceUnit)

	r, err := c.ReadDeviceIdentification(t.Context(), modbus.ReadDeviceIDBasic)

	checkException(t, err, modbus.EncapsulatedInterfaceTransport, modbus.IllegalFunction)
	if r.Objects != nil || len(r.Transactions) != 1 {
		t.Errorf("objects %v, %d transactions; want none and 1", r.Objects, len(r.Transactions))
	}
	o, err := c.ReadDeviceIdentificationObject(t.Context(), 0x00)
	checkException(t, err, modbus.EncapsulatedInterfaceTransport, modbus.IllegalFunction)
	if o.Object != nil {
		t.Errorf("object %v returned with an exception", o.Object)
	}
}

// TestLibmodbus_rawRequests: raw requests of every category reach
// libmodbus unchanged, and its answers are returned as they are. Of the
// serial-line-only codes libmodbus 3.2.0 implements only Report Server ID
// 0x11, which it answers with byte count 10, server ID 0xB4, run indicator
// 0xFF and "LMB3.2.0"; everything else is exception 01.
func TestLibmodbus_rawRequests(t *testing.T) {
	serverID := append([]byte{0x11, 0x0A, 0xB4, 0xFF}, "LMB3.2.0"...)
	confirmed, rejected := client.OutcomeConfirmed, client.OutcomeRejected
	illegal := func(fc byte) []byte { return []byte{fc | 0x80, 0x01} }
	testRawRequests(t, libmodbus, []rawCase{
		{"Read Device Identification", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x01, 0x00}}, modbus.CategoryPublic, illegal(0x2B), rejected, nil},
		{"CANopen General Reference", modbus.PDU{Function: 0x2B, Data: []byte{0x0D, 0x00, 0x01}}, modbus.CategoryPublic, illegal(0x2B), rejected, nil},
		{"reserved MEI type 15", modbus.PDU{Function: 0x2B, Data: []byte{0x0F}}, modbus.CategoryReserved, illegal(0x2B), rejected, nil},
		{"serial line only: Read Exception Status", modbus.PDU{Function: 0x07}, modbus.CategorySerialLineOnly, illegal(0x07), rejected, nil},
		{"serial line only: Diagnostics Return Query Data", modbus.PDU{Function: 0x08, Data: []byte{0x00, 0x00, 0xA5, 0x37}}, modbus.CategorySerialLineOnly, illegal(0x08), rejected, nil},
		{"reserved Diagnostics sub-function 19", modbus.PDU{Function: 0x08, Data: []byte{0x00, 0x13, 0x00, 0x00}}, modbus.CategoryReserved, illegal(0x08), rejected, nil},
		{"serial line only: Get Comm Event Counter", modbus.PDU{Function: 0x0B}, modbus.CategorySerialLineOnly, illegal(0x0B), rejected, nil},
		{"serial line only: Get Comm Event Log", modbus.PDU{Function: 0x0C}, modbus.CategorySerialLineOnly, illegal(0x0C), rejected, nil},
		{"serial line only: Report Server ID", modbus.PDU{Function: 0x11}, modbus.CategorySerialLineOnly, serverID, confirmed, nil},
		{"user-defined", modbus.PDU{Function: 0x41, Data: []byte{0x01}}, modbus.CategoryUserDefined, illegal(0x41), rejected, nil},
		{"reserved", modbus.PDU{Function: 0x5A}, modbus.CategoryReserved, illegal(0x5A), rejected, nil},
		{"unassigned", modbus.PDU{Function: 0x7C}, modbus.CategoryUnassigned, illegal(0x7C), rejected, nil},
	})
}
