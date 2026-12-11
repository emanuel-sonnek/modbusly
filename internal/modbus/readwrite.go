package modbus

import "encoding/binary"

// ReadWriteMultipleRegisters is the function code of Read/Write Multiple
// Registers (APP §6.17).
const ReadWriteMultipleRegisters FunctionCode = 0x17

// Quantity limits of one Read/Write Multiple Registers request (APP §6.17).
// They apply to each side independently and keep both PDUs within
// MaxPDUSize: the request has 10 + 2 × 121 = 252 bytes, the response
// 2 + 2 × 125 = 252.
const (
	// MaxReadWriteReadRegisters is the largest quantity to read, 0x007D.
	MaxReadWriteReadRegisters = 125
	// MaxReadWriteWriteRegisters is the largest quantity to write, 0x0079.
	MaxReadWriteWriteRegisters = 121
)

// readWriteKind describes the read side of Read/Write Multiple Registers
// for the response checks shared with the read function codes.
var readWriteKind = readKind{
	items:       "registers to read",
	field:       "read registers value",
	maxQuantity: MaxReadWriteReadRegisters,
	spec:        "APP §6.17",
}

// ReadWriteMultipleRegistersRequest writes len(WriteValues) contiguous
// holding registers starting at the zero-based WriteAddress, then reads
// ReadQuantity contiguous holding registers starting at the zero-based
// ReadAddress, in one transaction (APP §6.17). WriteValues[i] is the new
// value of the register at WriteAddress + i; the quantity to write is
// len(WriteValues).
//
// The server performs the write before the read. Where the two ranges
// overlap, the read therefore returns the values just written, unless the
// device changed them in between. The ranges are independent: each has its
// own quantity limit, and they may be disjoint, overlap or coincide.
type ReadWriteMultipleRegistersRequest struct {
	ReadAddress  uint16
	ReadQuantity uint16
	WriteAddress uint16
	WriteValues  []uint16
}

// Validate reports whether r may be sent: the quantity to read is within 1
// and MaxReadWriteReadRegisters, the quantity to write within 1 and
// MaxReadWriteWriteRegisters (APP §6.17), and each range ends within the
// data table, Address + quantity ≤ TableSize (Modbusly policy from APP
// §4.3, as for reads). As in APP Figure 27, both quantities are checked
// before the ranges; read before write.
func (r ReadWriteMultipleRegistersRequest) Validate() error {
	if err := checkQuantity(int(r.ReadQuantity), MaxReadWriteReadRegisters, "registers to read", "APP §6.17"); err != nil {
		return err
	}
	if err := checkQuantity(len(r.WriteValues), MaxReadWriteWriteRegisters, "registers to write", "APP §6.17"); err != nil {
		return err
	}
	if err := checkAddressRange(r.ReadAddress, int(r.ReadQuantity), "registers to read"); err != nil {
		return err
	}
	return checkAddressRange(r.WriteAddress, len(r.WriteValues), "registers to write")
}

// Encode returns the request PDU: function code, read starting address,
// quantity to read, write starting address, quantity to write, write byte
// count 2 × quantity to write, and the values to write, each register high
// byte first (APP §4.2, §6.17). It fails if Validate does.
func (r ReadWriteMultipleRegistersRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	data := make([]byte, 9, 9+2*len(r.WriteValues))
	binary.BigEndian.PutUint16(data, r.ReadAddress)
	binary.BigEndian.PutUint16(data[2:], r.ReadQuantity)
	binary.BigEndian.PutUint16(data[4:], r.WriteAddress)
	binary.BigEndian.PutUint16(data[6:], uint16(len(r.WriteValues)))
	data[8] = byte(2 * len(r.WriteValues))
	for _, v := range r.WriteValues {
		data = binary.BigEndian.AppendUint16(data, v)
	}
	return PDU{Function: ReadWriteMultipleRegisters, Data: data}, nil
}

// ParseRegisters decodes the response to r (APP §6.17). values[i] is the
// holding register at r.ReadAddress + i as the server read it after the
// write, sent high byte first (APP §4.2). The normal response does not
// repeat the write; the server sends it only after the write was performed.
//
// The checks run as for Read Holding Registers: function code, byte count
// present, byte count equal to 2 × r.ReadQuantity, data exactly that long;
// a failure is a *ProtocolError. An exception response is returned as an
// *ExceptionError. Values are never returned together with an error. It
// fails with Validate's error if r is invalid.
func (r ReadWriteMultipleRegistersRequest) ParseRegisters(resp PDU) ([]uint16, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	data, err := responseData(ReadWriteMultipleRegisters, r.ReadQuantity, readWriteKind, resp, 2*int(r.ReadQuantity))
	if err != nil {
		return nil, err
	}
	return decodeRegisters(data), nil
}
