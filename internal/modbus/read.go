package modbus

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Function codes of the read operations (APP §6.1–§6.4).
const (
	ReadCoils            FunctionCode = 0x01
	ReadDiscreteInputs   FunctionCode = 0x02
	ReadHoldingRegisters FunctionCode = 0x03
	ReadInputRegisters   FunctionCode = 0x04
)

// Quantity limits of one read request. Both keep the response within
// MaxPDUSize: 2 + 2000/8 and 2 + 2 × 125 bytes.
const (
	// MaxReadBits is the largest quantity of coils or discrete inputs,
	// 0x07D0 (APP §6.1, §6.2).
	MaxReadBits = 2000
	// MaxReadRegisters is the largest quantity of holding or input
	// registers, 0x007D (APP §6.3, §6.4).
	MaxReadRegisters = 125
)

// TableSize is the number of items in each data table, addressed 0–65535
// (APP §4.3, §4.4).
const TableSize = 65536

// Kinds of request errors. A request that fails validation must not be
// sent; its error wraps one of these or ErrFunctionCode. Request errors are
// plain errors, not *ProtocolError, because nothing was received.
var (
	// ErrQuantity means the quantity of a request is outside the limits of
	// its function code.
	ErrQuantity = errors.New("quantity out of range")
	// ErrAddressRange means a request reaches beyond the last address of
	// its data table.
	ErrAddressRange = errors.New("address range beyond the data table")
)

// ReadRequest reads Quantity contiguous items of one data table, starting
// at the zero-based Address (APP §4.4: the item numbered 1 has address 0).
// The function code selects the data table.
type ReadRequest struct {
	// Function is ReadCoils, ReadDiscreteInputs, ReadHoldingRegisters or
	// ReadInputRegisters.
	Function FunctionCode
	Address  uint16
	Quantity uint16
}

// readKind describes the function codes ReadRequest supports.
type readKind struct {
	items       string // name of the data items, for messages
	field       string // name of the response data field in APP
	maxQuantity int
	bits        bool
	spec        string
}

func readKindOf(fc FunctionCode) (readKind, bool) {
	switch fc {
	case ReadCoils:
		return readKind{"coils", "coil status", MaxReadBits, true, "APP §6.1"}, true
	case ReadDiscreteInputs:
		return readKind{"discrete inputs", "input status", MaxReadBits, true, "APP §6.2"}, true
	case ReadHoldingRegisters:
		return readKind{"holding registers", "register values", MaxReadRegisters, false, "APP §6.3"}, true
	case ReadInputRegisters:
		return readKind{"input registers", "input registers", MaxReadRegisters, false, "APP §6.4"}, true
	}
	return readKind{}, false
}

// Validate reports whether r may be sent: the function code is one of the
// four read codes, the quantity is within 1 and MaxReadBits or
// MaxReadRegisters (APP §6.1–§6.4), and the range ends within the data
// table, that is Address + Quantity ≤ TableSize. The last rule is Modbusly
// policy derived from APP §4.3: no server can satisfy such a request.
func (r ReadRequest) Validate() error {
	_, err := r.kind()
	return err
}

func (r ReadRequest) kind() (readKind, error) {
	k, ok := readKindOf(r.Function)
	if !ok {
		return readKind{}, fmt.Errorf("modbus: %w: 0x%02X is not a read function code 0x01..0x04", ErrFunctionCode, byte(r.Function))
	}
	if err := checkRange(r.Address, int(r.Quantity), k.maxQuantity, k.items, k.spec); err != nil {
		return readKind{}, err
	}
	return k, nil
}

// checkRange reports whether quantity items starting at address are a
// valid request range: the quantity is within 1 and maxQuantity, and the
// range ends within the data table (APP §4.3). items names the items and
// spec cites the limit, for the message.
func checkRange(address uint16, quantity, maxQuantity int, items, spec string) error {
	if err := checkQuantity(quantity, maxQuantity, items, spec); err != nil {
		return err
	}
	return checkAddressRange(address, quantity, items)
}

// checkQuantity reports whether quantity is within 1 and maxQuantity.
func checkQuantity(quantity, maxQuantity int, items, spec string) error {
	if quantity < 1 || quantity > maxQuantity {
		return fmt.Errorf("modbus: %w: %d %s, want 1..%d (%s)", ErrQuantity, quantity, items, maxQuantity, spec)
	}
	return nil
}

// checkAddressRange reports whether quantity items starting at address
// end within the data table (APP §4.3).
func checkAddressRange(address uint16, quantity int, items string) error {
	if end := int(address) + quantity; end > TableSize {
		return fmt.Errorf("modbus: %w: %d %s from address %d reach address %d, the last is %d (APP §4.3)",
			ErrAddressRange, quantity, items, address, end-1, TableSize-1)
	}
	return nil
}

// Encode returns the request PDU: function code, starting address and
// quantity, both big-endian (APP §4.2, §6.1–§6.4). It fails if Validate
// does.
func (r ReadRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	data := make([]byte, 4)
	binary.BigEndian.PutUint16(data, r.Address)
	binary.BigEndian.PutUint16(data[2:], r.Quantity)
	return PDU{Function: r.Function, Data: data}, nil
}

// ParseBits decodes the response to r, a Read Coils or Read Discrete Inputs
// request (APP §6.1, §6.2). values[i] is the status of the item at
// r.Address + i; true means ON (1). The bits are packed least significant
// bit first: bit 0 of the first data byte is the item at r.Address.
//
// The byte count must be ⌈r.Quantity/8⌉ and the data exactly that long;
// otherwise the error is a *ProtocolError. Non-zero padding bits above the
// last item are returned as a protocol deviation, because the values are
// still unambiguous. An exception response is returned as an
// *ExceptionError. Values are never returned together with an error.
func (r ReadRequest) ParseBits(resp PDU) (values []bool, deviations []ProtocolDeviation, err error) {
	k, err := r.kind()
	if err != nil {
		return nil, nil, err
	}
	if !k.bits {
		return nil, nil, fmt.Errorf("modbus: %w: ParseBits needs function code 0x01 or 0x02, not 0x%02X", ErrFunctionCode, byte(r.Function))
	}
	data, err := responseData(r.Function, r.Quantity, k, resp, (int(r.Quantity)+7)/8)
	if err != nil {
		return nil, nil, err
	}
	values = make([]bool, r.Quantity)
	for i := range values {
		values[i] = data[i/8]>>(i%8)&1 == 1
	}
	if used := int(r.Quantity) % 8; used != 0 {
		if last := data[len(data)-1]; last>>used != 0 {
			deviations = append(deviations, ProtocolDeviation{
				Field:  k.field + " padding",
				Detail: fmt.Sprintf("last data byte 0x%02X has non-zero bits above bit %d, want them 0", last, used-1),
				Spec:   k.spec,
			})
		}
	}
	return values, deviations, nil
}

// ParseRegisters decodes the response to r, a Read Holding Registers or
// Read Input Registers request (APP §6.3, §6.4). values[i] is the register
// at r.Address + i, sent high byte first (APP §4.2). Each register stays a
// separate 16-bit value: combining registers into wider data types is an
// interpretation outside the specification.
//
// The byte count must be 2 × r.Quantity and the data exactly that long;
// otherwise the error is a *ProtocolError. An exception response is
// returned as an *ExceptionError. Values are never returned together with
// an error.
func (r ReadRequest) ParseRegisters(resp PDU) ([]uint16, error) {
	k, err := r.kind()
	if err != nil {
		return nil, err
	}
	if k.bits {
		return nil, fmt.Errorf("modbus: %w: ParseRegisters needs function code 0x03 or 0x04, not 0x%02X", ErrFunctionCode, byte(r.Function))
	}
	data, err := responseData(r.Function, r.Quantity, k, resp, 2*int(r.Quantity))
	if err != nil {
		return nil, err
	}
	return decodeRegisters(data), nil
}

// decodeRegisters returns the big-endian 16-bit words of data, whose length
// is even.
func decodeRegisters(data []byte) []uint16 {
	values := make([]uint16, len(data)/2)
	for i := range values {
		values[i] = binary.BigEndian.Uint16(data[2*i:])
	}
	return values
}

// responseData checks the function code, byte count and length of resp,
// the response to a request with function code fc for quantity items of
// kind k, and returns its data after the byte count, which is n bytes long.
func responseData(fc FunctionCode, quantity uint16, k readKind, resp PDU, n int) ([]byte, error) {
	if err := checkResponseFunction(fc, resp); err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, &ProtocolError{Kind: ErrTruncated, Field: "byte count", Detail: "missing", Spec: k.spec}
	}
	if count := int(resp.Data[0]); count != n {
		return nil, &ProtocolError{
			Kind:   ErrByteCount,
			Field:  "byte count",
			Detail: fmt.Sprintf("%d, want %d for %d %s", count, n, quantity, k.items),
			Spec:   k.spec,
		}
	}
	data := resp.Data[1:]
	if len(data) < n {
		return nil, &ProtocolError{
			Kind:   ErrTruncated,
			Field:  k.field,
			Detail: fmt.Sprintf("%d bytes, byte count announces %d", len(data), n),
			Spec:   k.spec,
		}
	}
	if len(data) > n {
		return nil, &ProtocolError{
			Kind:   ErrTrailingData,
			Field:  k.field,
			Detail: fmt.Sprintf("%d bytes, byte count announces %d", len(data), n),
			Spec:   k.spec,
		}
	}
	return data, nil
}
