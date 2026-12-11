package modbus

import (
	"encoding/binary"
	"fmt"
)

// Function codes of the standard write operations (APP §6.5, §6.6, §6.11,
// §6.12).
const (
	WriteSingleCoil        FunctionCode = 0x05
	WriteSingleRegister    FunctionCode = 0x06
	WriteMultipleCoils     FunctionCode = 0x0F
	WriteMultipleRegisters FunctionCode = 0x10
)

// Quantity limits of one write request. Both keep the request within
// MaxPDUSize: 6 + 1968/8 and 6 + 2 × 123 bytes.
const (
	// MaxWriteBits is the largest quantity of coils in one Write Multiple
	// Coils request, 0x07B0 (APP §6.11).
	MaxWriteBits = 1968
	// MaxWriteRegisters is the largest quantity of registers in one Write
	// Multiple Registers request, 0x007B (APP §6.12).
	MaxWriteRegisters = 123
)

// The only output values Write Single Coil allows (APP §6.5): "All other
// values are illegal and will not affect the output."
const (
	coilOn  uint16 = 0xFF00
	coilOff uint16 = 0x0000
)

// WriteSingleCoilRequest sets the coil at the zero-based Address to ON or
// OFF (APP §6.5). Every address 0–65535 is valid. The value is a bool, so a
// request can only encode the output values 0xFF00 (ON) and 0x0000 (OFF);
// all other values are illegal.
type WriteSingleCoilRequest struct {
	Address uint16
	On      bool
}

// Validate reports whether r may be sent. Every Write Single Coil request
// is valid; Validate exists so that all write requests share it.
func (r WriteSingleCoilRequest) Validate() error { return nil }

func (r WriteSingleCoilRequest) value() uint16 {
	if r.On {
		return coilOn
	}
	return coilOff
}

// Encode returns the request PDU: function code, output address and output
// value, both big-endian (APP §4.2, §6.5). It never fails.
func (r WriteSingleCoilRequest) Encode() (PDU, error) {
	return PDU{Function: WriteSingleCoil, Data: twoFields(r.Address, r.value())}, nil
}

// CheckResponse checks the response to r. The normal response is an echo
// of the request (APP §6.5): output address and output value equal r's.
func (r WriteSingleCoilRequest) CheckResponse(resp PDU) error {
	return checkEcho(WriteSingleCoil, resp, "APP §6.5",
		echoField{"output address", r.Address},
		echoField{"output value", r.value()})
}

// WriteSingleRegisterRequest sets the holding register at the zero-based
// Address to Value (APP §6.6). Every address and every value 0–65535 is
// valid.
type WriteSingleRegisterRequest struct {
	Address uint16
	Value   uint16
}

// Validate reports whether r may be sent. Every Write Single Register
// request is valid; Validate exists so that all write requests share it.
func (r WriteSingleRegisterRequest) Validate() error { return nil }

// Encode returns the request PDU: function code, register address and
// register value, both big-endian (APP §4.2, §6.6). It never fails.
func (r WriteSingleRegisterRequest) Encode() (PDU, error) {
	return PDU{Function: WriteSingleRegister, Data: twoFields(r.Address, r.Value)}, nil
}

// CheckResponse checks the response to r. The normal response is an echo
// of the request (APP §6.6): register address and register value equal
// r's.
func (r WriteSingleRegisterRequest) CheckResponse(resp PDU) error {
	return checkEcho(WriteSingleRegister, resp, "APP §6.6",
		echoField{"register address", r.Address},
		echoField{"register value", r.Value})
}

// WriteMultipleCoilsRequest sets len(Values) contiguous coils starting at
// the zero-based Address (APP §6.11). Values[i] is the new state of the
// coil at Address + i; true means ON. The quantity of outputs is
// len(Values).
type WriteMultipleCoilsRequest struct {
	Address uint16
	Values  []bool
}

// Validate reports whether r may be sent: the quantity is within 1 and
// MaxWriteBits (APP §6.11), and the range ends within the data table,
// Address + quantity ≤ TableSize (Modbusly policy from APP §4.3, as for
// reads).
func (r WriteMultipleCoilsRequest) Validate() error {
	return checkRange(r.Address, len(r.Values), MaxWriteBits, "coils", "APP §6.11")
}

// Encode returns the request PDU: function code, starting address,
// quantity of outputs, byte count N = ⌈quantity/8⌉ and the output values
// packed least significant bit first, so that bit 0 of the first byte is
// the coil at Address; unused bits of the last byte are zero (APP §6.11).
// It fails if Validate does.
func (r WriteMultipleCoilsRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	n := (len(r.Values) + 7) / 8
	data := make([]byte, 5+n)
	binary.BigEndian.PutUint16(data, r.Address)
	binary.BigEndian.PutUint16(data[2:], uint16(len(r.Values)))
	data[4] = byte(n)
	for i, on := range r.Values {
		if on {
			data[5+i/8] |= 1 << (i % 8)
		}
	}
	return PDU{Function: WriteMultipleCoils, Data: data}, nil
}

// CheckResponse checks the response to r. The normal response carries the
// starting address and the quantity of outputs (APP §6.11), which must
// equal r's. It fails with Validate's error if r is invalid.
func (r WriteMultipleCoilsRequest) CheckResponse(resp PDU) error {
	if err := r.Validate(); err != nil {
		return err
	}
	return checkEcho(WriteMultipleCoils, resp, "APP §6.11",
		echoField{"starting address", r.Address},
		echoField{"quantity of outputs", uint16(len(r.Values))})
}

// WriteMultipleRegistersRequest sets len(Values) contiguous holding
// registers starting at the zero-based Address (APP §6.12). Values[i] is
// the new value of the register at Address + i. The quantity of registers
// is len(Values).
type WriteMultipleRegistersRequest struct {
	Address uint16
	Values  []uint16
}

// Validate reports whether r may be sent: the quantity is within 1 and
// MaxWriteRegisters (APP §6.12), and the range ends within the data table,
// Address + quantity ≤ TableSize (Modbusly policy from APP §4.3, as for
// reads).
func (r WriteMultipleRegistersRequest) Validate() error {
	return checkRange(r.Address, len(r.Values), MaxWriteRegisters, "registers", "APP §6.12")
}

// Encode returns the request PDU: function code, starting address,
// quantity of registers, byte count 2 × quantity and the register values,
// each high byte first (APP §4.2, §6.12). It fails if Validate does.
func (r WriteMultipleRegistersRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	data := make([]byte, 5, 5+2*len(r.Values))
	binary.BigEndian.PutUint16(data, r.Address)
	binary.BigEndian.PutUint16(data[2:], uint16(len(r.Values)))
	data[4] = byte(2 * len(r.Values))
	for _, v := range r.Values {
		data = binary.BigEndian.AppendUint16(data, v)
	}
	return PDU{Function: WriteMultipleRegisters, Data: data}, nil
}

// CheckResponse checks the response to r. The normal response carries the
// starting address and the quantity of registers (APP §6.12), which must
// equal r's. It fails with Validate's error if r is invalid.
func (r WriteMultipleRegistersRequest) CheckResponse(resp PDU) error {
	if err := r.Validate(); err != nil {
		return err
	}
	return checkEcho(WriteMultipleRegisters, resp, "APP §6.12",
		echoField{"starting address", r.Address},
		echoField{"quantity of registers", uint16(len(r.Values))})
}

// twoFields returns two big-endian 16-bit fields.
func twoFields(a, b uint16) []byte {
	return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(make([]byte, 0, 4), a), b)
}

// echoField is a 16-bit field that a write response must repeat.
type echoField struct {
	name string
	want uint16
}

// checkEcho checks that resp answers a request with function code fc and
// that its data consists of exactly the given fields, in order, each
// big-endian and equal to the request's value. The checks run in this
// order: function code, data length, then each field.
func checkEcho(fc FunctionCode, resp PDU, spec string, fields ...echoField) error {
	if err := checkResponseFunction(fc, resp); err != nil {
		return err
	}
	if n := 2 * len(fields); len(resp.Data) != n {
		kind := ErrTruncated
		if len(resp.Data) > n {
			kind = ErrTrailingData
		}
		names := fields[0].name
		for i, f := range fields[1:] {
			sep := ", "
			if i == len(fields)-2 {
				sep = " and "
			}
			names += sep + f.name
		}
		return &ProtocolError{
			Kind:   kind,
			Field:  names,
			Detail: fmt.Sprintf("%d data bytes, want %d", len(resp.Data), n),
			Spec:   spec,
		}
	}
	for i, f := range fields {
		if got := binary.BigEndian.Uint16(resp.Data[2*i:]); got != f.want {
			return &ProtocolError{
				Kind:   ErrEcho,
				Field:  f.name,
				Detail: fmt.Sprintf("0x%04X, request 0x%04X", got, f.want),
				Spec:   spec,
			}
		}
	}
	return nil
}
