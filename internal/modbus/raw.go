package modbus

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// FunctionCategory is the category of a request function code (APP §5,
// Annex A; docs/compliance.md §1–§6). It decides how Modbusly may offer a
// request: only CategoryPublic codes are standard Modbus TCP features; the
// others can be sent only as a raw request, after the user was warned of
// the category.
type FunctionCategory int

const (
	// CategoryInvalid is not a request: function code 0, a code from 0x80
	// (exception responses), or a request to 0x08 or 0x2B without the
	// sub-function or MEI type that decides its category. The zero value.
	CategoryInvalid FunctionCategory = iota
	// CategoryPublic: a public function code that APP assigns without a
	// serial line restriction: 0x01–0x06, 0x0F, 0x10, 0x14–0x18, and 0x2B
	// with MEI type 13 or 14 (APP §5.1, §6.19).
	CategoryPublic
	// CategorySerialLineOnly: a public function code that APP defines for
	// serial line only: 0x07, 0x08 with sub-functions 0–18 and 20, 0x0B,
	// 0x0C, 0x11 (APP §5.1, §6.7–§6.10, §6.13). A gateway may forward it to
	// a serial device; a Modbus TCP server need not implement it.
	CategorySerialLineOnly
	// CategoryUserDefined: 65–72 and 100–110, whose meaning each vendor
	// chooses (APP §5).
	CategoryUserDefined
	// CategoryReserved: reserved for legacy products and not available
	// for public use (APP Annex A): 9, 10, 13, 14, 41, 42, 90, 91,
	// 125–127, sub-functions 19 and 21–65535 of 0x08, and MEI types 0–12
	// and 15–255 of 0x2B.
	CategoryReserved
	// CategoryUnassigned: a public function code that APP does not assign
	// yet, reserved for future public use (APP §5).
	CategoryUnassigned
)

func (c FunctionCategory) String() string {
	switch c {
	case CategoryInvalid:
		return "invalid"
	case CategoryPublic:
		return "public"
	case CategorySerialLineOnly:
		return "serial line only"
	case CategoryUserDefined:
		return "user-defined"
	case CategoryReserved:
		return "reserved"
	case CategoryUnassigned:
		return "unassigned"
	}
	return fmt.Sprintf("FunctionCategory(%d)", int(c))
}

// Diagnostics is function code 0x08 (APP §6.8, serial line only). Its
// first two data bytes are the sub-function.
const Diagnostics FunctionCode = 0x08

// ClassifyRequest returns the category of request p (APP §5, §5.1,
// Annex A). For 0x08 the category depends on the sub-function, for 0x2B on
// the MEI type; without them p is CategoryInvalid. ClassifyRequest checks
// nothing else about p.
func ClassifyRequest(p PDU) FunctionCategory {
	switch fc := p.Function; {
	case fc == 0 || fc.IsException():
		return CategoryInvalid
	case fc == Diagnostics:
		if len(p.Data) < 2 {
			return CategoryInvalid
		}
		// APP §5.1 lists sub-functions 00–18 and 20; Annex A reserves 19
		// and 21–65535.
		if sub := binary.BigEndian.Uint16(p.Data); sub <= 18 || sub == 20 {
			return CategorySerialLineOnly
		}
		return CategoryReserved
	case fc == EncapsulatedInterfaceTransport:
		if len(p.Data) < 1 {
			return CategoryInvalid
		}
		if mei := MEIType(p.Data[0]); mei == MEICANopenGeneralReference || mei == MEIReadDeviceIdentification {
			return CategoryPublic
		}
		return CategoryReserved
	default:
		return functionCategories[fc]
	}
}

// functionCategories holds the category of every request function code
// 1–127 other than 0x08 and 0x2B, built from the lists of APP §5, §5.1
// and Annex A; codes not listed there are unassigned.
var functionCategories = func() [128]FunctionCategory {
	var t [128]FunctionCategory
	for fc := 1; fc < len(t); fc++ {
		t[fc] = CategoryUnassigned
	}
	for _, fc := range []int{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x0F, 0x10, 0x14, 0x15, 0x16, 0x17, 0x18} {
		t[fc] = CategoryPublic
	}
	for _, fc := range []int{0x07, 0x0B, 0x0C, 0x11} {
		t[fc] = CategorySerialLineOnly
	}
	for fc := 65; fc <= 72; fc++ {
		t[fc] = CategoryUserDefined
	}
	for fc := 100; fc <= 110; fc++ {
		t[fc] = CategoryUserDefined
	}
	for _, fc := range []int{9, 10, 13, 14, 41, 42, 90, 91, 125, 126, 127} {
		t[fc] = CategoryReserved
	}
	return t
}()

// ErrCategory means a raw request's function category is not the one the
// caller confirmed. It is a request error: nothing is sent.
var ErrCategory = errors.New("function category not confirmed")

// RawRequest is a request whose data Modbusly does not interpret: an
// expert tool to send any request function code, for example a
// user-defined one, and to see the server's answer as it is
// (docs/compliance.md §1). Because Modbusly cannot know what such a
// request does, it is treated as a write.
//
// It keeps every framing rule: the PDU has function code 1–127 and at most
// MaxPDUSize bytes (APP §4.1), and it travels as one Modbus TCP
// transaction with its own transaction identifier, so it is matched,
// timed out and never repeated like every other request.
type RawRequest struct {
	PDU PDU
	// Category is the category the caller warned the user about and the
	// user confirmed. The request is sent only if it equals
	// ClassifyRequest(PDU), so a request is never sent under a category
	// it does not have; the zero value matches no request.
	Category FunctionCategory
}

// Validate reports whether r may be sent: the PDU is a valid request (APP
// §4.1; ErrFunctionCode, ErrPDUSize), a request to 0x08 carries its 2-byte
// sub-function (APP §6.8) and one to 0x2B its MEI type (APP §6.19), both
// ErrPDUSize, and its category is r.Category (ErrCategory).
func (r RawRequest) Validate() error {
	if err := r.PDU.ValidateRequest(); err != nil {
		return err
	}
	switch {
	case r.PDU.Function == Diagnostics && len(r.PDU.Data) < 2:
		return fmt.Errorf("modbus: %w: function code 0x08 needs its 2-byte sub-function (APP §6.8)", ErrPDUSize)
	case r.PDU.Function == EncapsulatedInterfaceTransport && len(r.PDU.Data) < 1:
		return fmt.Errorf("modbus: %w: function code 0x2B needs its MEI type (APP §6.19)", ErrPDUSize)
	}
	if got := ClassifyRequest(r.PDU); got != r.Category {
		return fmt.Errorf("modbus: %w: function code 0x%02X is %v, confirmed as %v (APP §5, Annex A)",
			ErrCategory, byte(r.PDU.Function), got, r.Category)
	}
	return nil
}

// Encode returns a copy of r.PDU, so that the caller may reuse its data.
// It fails if Validate does.
func (r RawRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	return PDU{Function: r.PDU.Function, Data: append([]byte(nil), r.PDU.Data...)}, nil
}

// CheckResponse checks the response to r as far as the specification
// allows without knowing the function: its function code (an exception
// response is an *ExceptionError), and for 0x2B the MEI type, which a
// normal response repeats (APP §6.19). The rest of the response is not
// interpreted. It fails with Validate's error if r is invalid.
func (r RawRequest) CheckResponse(resp PDU) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if err := checkResponseFunction(r.PDU.Function, resp); err != nil {
		return err
	}
	if r.PDU.Function == EncapsulatedInterfaceTransport {
		return checkMEIEcho(MEIType(r.PDU.Data[0]), resp.Data)
	}
	return nil
}
