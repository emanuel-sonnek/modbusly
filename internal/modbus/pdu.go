// Package modbus holds the transport-independent part of the Modbus
// application protocol: the protocol data unit (PDU), the codecs of
// individual function codes, exception responses, the errors reported when
// a received frame violates the specification, and the deviations reported
// when it differs from it but can still be used.
//
// The normative source is the MODBUS Application Protocol Specification
// V1.1b3, cited as "APP §4.1"; the rules Modbusly follows are listed in
// docs/compliance.md. Every byte received from a server is untrusted, so
// parsing checks each limit before data is handed on. Codecs exist so far
// for the read function codes 0x01–0x04 (ReadRequest), the write function
// codes 0x05, 0x06, 0x0F, 0x10, 0x15 and 0x16 (one request type each),
// Read/Write Multiple Registers 0x17 (ReadWriteMultipleRegistersRequest),
// Read File Record 0x14 (ReadFileRecordRequest), Read FIFO Queue 0x18
// (ReadFIFOQueueRequest) and Read Device Identification 0x2B / 0x0E
// (ReadDeviceIdentificationRequest, with DeviceIdentificationStream for
// stream access). Every other request, including the CANopen General
// Reference 0x2B / 0x0D whose content APP leaves to CiA, can be sent only
// as a RawRequest, whose response is not interpreted; ClassifyRequest
// tells public, serial-line-only, user-defined, reserved and unassigned
// function codes apart (APP §5, Annex A).
//
// Codecs are pure: validating or encoding a request never sends it. A
// write request's CheckResponse accepts only a normal response that
// repeats every field the specification says it repeats; any other normal
// response is a *ProtocolError and an exception response an
// *ExceptionError. Only a nil error confirms the write. Read/Write
// Multiple Registers is answered with the registers read instead of an
// echo; its ParseRegisters confirms the write exactly when it returns
// values.
//
// Request types expose the meaning of a request, not its framing: byte
// counts, record lengths and the file record reference type are derived
// when encoding, so a request cannot announce a length it does not carry.
//
// Addresses are zero-based, as carried in the PDU (APP §4.4). Codecs return
// raw items, bits or 16-bit registers; they never combine registers into
// wider data types, which is an interpretation outside the specification.
package modbus

import "fmt"

// PDU size limits (APP §4.1). The 253-byte maximum is inherited from the
// 256-byte serial line ADU minus server address and CRC; Modbus TCP keeps it,
// which makes the TCP ADU at most 253 + 7 = 260 bytes.
const (
	// MinPDUSize is a function code without data, which APP §4.1 allows:
	// "The data field may be nonexistent".
	MinPDUSize = 1
	// MaxPDUSize is the largest PDU in bytes.
	MaxPDUSize = 253
)

// exceptionPDUSize is the size of mb_excep_rsp_pdu: exception function code
// and exception code (APP §4.1, §7).
const exceptionPDUSize = 2

// FunctionCode is the first byte of a PDU (APP §4.1). Valid request codes are
// 1–127; a server answers with the request code, or with the request code
// plus 0x80 to signal an exception response.
type FunctionCode uint8

// exceptionFlag is the most significant bit, which a server sets in the
// function code of an exception response (APP §4.1, §7).
const exceptionFlag FunctionCode = 0x80

// IsException reports whether fc is the function code of an exception
// response (APP §7).
func (fc FunctionCode) IsException() bool { return fc&exceptionFlag != 0 }

// PDU is a protocol data unit: a function code followed by data whose layout
// depends on the function code (APP §4.1). It is the binary form of both
// requests and responses; this type does not interpret Data.
type PDU struct {
	Function FunctionCode
	Data     []byte
}

// Size returns the encoded size of p in bytes.
func (p PDU) Size() int { return 1 + len(p.Data) }

// ValidateRequest reports whether p may be sent as a request: its function
// code is 1–127 (APP §4.1; codes from 128 are exception responses) and it
// fits into MaxPDUSize bytes.
func (p PDU) ValidateRequest() error {
	if err := p.validate(); err != nil {
		return err
	}
	if p.Function.IsException() {
		return fmt.Errorf("modbus: %w: request function code 0x%02X is in the exception range 0x80..0xFF (APP §4.1)",
			ErrFunctionCode, byte(p.Function))
	}
	return nil
}

// validate checks the rules that hold for a PDU in either direction, so that
// no PDU violating them can be encoded.
func (p PDU) validate() error {
	if p.Function == 0 {
		return fmt.Errorf("modbus: %w: function code 0 is not valid (APP §4.1)", ErrFunctionCode)
	}
	if p.Size() > MaxPDUSize {
		return fmt.Errorf("modbus: %w: %d bytes exceed the maximum of %d (APP §4.1)", ErrPDUSize, p.Size(), MaxPDUSize)
	}
	return nil
}

// AppendBinary appends the encoded p to b. It returns b unchanged and an
// error if the function code is 0 or p is larger than MaxPDUSize, because no
// such PDU is valid in either direction (APP §4.1). Callers sending a request
// check it with ValidateRequest first.
func (p PDU) AppendBinary(b []byte) ([]byte, error) {
	if err := p.validate(); err != nil {
		return b, err
	}
	b = append(b, byte(p.Function))
	return append(b, p.Data...), nil
}

// MarshalBinary encodes p as AppendBinary does.
func (p PDU) MarshalBinary() ([]byte, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	return p.AppendBinary(make([]byte, 0, p.Size()))
}

// ParseResponse splits a received response PDU into function code and data
// and checks the rules that hold for every response:
//
//   - the PDU has 1 to MaxPDUSize bytes (APP §4.1);
//   - the function code is neither 0 nor 0x80, the exception code of the
//     invalid function code 0 (APP §4.1);
//   - an exception response has exactly 2 bytes, function code and exception
//     code (APP §4.1 mb_excep_rsp_pdu, §7).
//
// Whether the function code matches the request and the data matches the
// function code is checked by the caller. Errors are *ProtocolError. The
// returned Data shares memory with b; its capacity ends at len(b), so
// appending to it never overwrites b.
func ParseResponse(b []byte) (PDU, error) {
	if len(b) < MinPDUSize || len(b) > MaxPDUSize {
		return PDU{}, &ProtocolError{
			Kind:   ErrPDUSize,
			Field:  "PDU",
			Detail: fmt.Sprintf("%d bytes, want %d..%d", len(b), MinPDUSize, MaxPDUSize),
			Spec:   "APP §4.1",
		}
	}
	fc := FunctionCode(b[0])
	if fc == 0 || fc == exceptionFlag {
		return PDU{}, &ProtocolError{
			Kind:   ErrFunctionCode,
			Field:  "function code",
			Detail: fmt.Sprintf("0x%02X is not a valid response function code", byte(fc)),
			Spec:   "APP §4.1",
		}
	}
	if fc.IsException() && len(b) != exceptionPDUSize {
		return PDU{}, &ProtocolError{
			Kind:   ErrPDUSize,
			Field:  "exception response PDU",
			Detail: fmt.Sprintf("%d bytes, want %d", len(b), exceptionPDUSize),
			Spec:   "APP §4.1, §7",
		}
	}
	return PDU{Function: fc, Data: b[1:len(b):len(b)]}, nil
}
