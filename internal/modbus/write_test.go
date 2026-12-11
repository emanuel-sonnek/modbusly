package modbus

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// writeRequest is the method set shared by the write request types whose
// normal response is an echo.
type writeRequest interface {
	Validate() error
	Encode() (PDU, error)
	CheckResponse(PDU) error
}

// encoded returns the encoded request PDU of r, failing the test on error.
func encoded(t *testing.T, r writeRequest) []byte {
	t.Helper()
	p, err := r.Encode()
	if err != nil {
		t.Fatalf("%+v.Encode() error = %v", r, err)
	}
	b, err := p.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary() error = %v", err)
	}
	if err := p.ValidateRequest(); err != nil {
		t.Errorf("encoded request fails ValidateRequest: %v", err)
	}
	return b
}

// response splits a response PDU written as bytes, without any check.
func response(b ...byte) PDU { return PDU{Function: FunctionCode(b[0]), Data: b[1:]} }

func TestWriteRequests_specificationExamples(t *testing.T) {
	tests := []struct {
		name    string
		req     writeRequest
		wantPDU []byte
		resp    []byte
	}{
		{
			name:    "APP §6.5 writes coil 173 ON at address 172",
			req:     WriteSingleCoilRequest{Address: 172, On: true},
			wantPDU: []byte{0x05, 0x00, 0xAC, 0xFF, 0x00},
			resp:    []byte{0x05, 0x00, 0xAC, 0xFF, 0x00},
		},
		{
			name:    "APP §6.6 writes register 2 at address 1 to 0x0003",
			req:     WriteSingleRegisterRequest{Address: 1, Value: 3},
			wantPDU: []byte{0x06, 0x00, 0x01, 0x00, 0x03},
			resp:    []byte{0x06, 0x00, 0x01, 0x00, 0x03},
		},
		{
			// CD = 1100 1101 holds outputs 27..20 MSB first, 01 = 0000
			// 0001 outputs 29..28; listed here from output 20 upwards.
			name:    "APP §6.11 writes 10 coils from coil 20 at address 19",
			req:     WriteMultipleCoilsRequest{Address: 19, Values: bits("10110011 10")},
			wantPDU: []byte{0x0F, 0x00, 0x13, 0x00, 0x0A, 0x02, 0xCD, 0x01},
			resp:    []byte{0x0F, 0x00, 0x13, 0x00, 0x0A},
		},
		{
			name:    "APP §6.12 writes 0x000A and 0x0102 from address 1",
			req:     WriteMultipleRegistersRequest{Address: 1, Values: []uint16{0x000A, 0x0102}},
			wantPDU: []byte{0x10, 0x00, 0x01, 0x00, 0x02, 0x04, 0x00, 0x0A, 0x01, 0x02},
			resp:    []byte{0x10, 0x00, 0x01, 0x00, 0x02},
		},
		{
			name:    "APP §6.16 masks register 5 at address 4 with And_Mask 0x00F2 and Or_Mask 0x0025",
			req:     MaskWriteRegisterRequest{Address: 4, AndMask: 0x00F2, OrMask: 0x0025},
			wantPDU: []byte{0x16, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25},
			resp:    []byte{0x16, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.req.Validate(); err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
			if got := encoded(t, tt.req); !bytes.Equal(got, tt.wantPDU) {
				t.Errorf("request PDU = % X, want % X", got, tt.wantPDU)
			}
			if err := tt.req.CheckResponse(response(tt.resp...)); err != nil {
				t.Errorf("CheckResponse(% X) = %v, want nil", tt.resp, err)
			}
		})
	}
}

func TestWriteSingleCoilRequest_onlyTheTwoLegalValuesCanBeEncoded(t *testing.T) {
	// APP §6.5: 0xFF00 requests ON, 0x0000 OFF, all other values are
	// illegal. The request has a bool, so no other value is expressible.
	for _, address := range []uint16{0, 172, 0xFFFF} {
		on := encoded(t, WriteSingleCoilRequest{Address: address, On: true})
		off := encoded(t, WriteSingleCoilRequest{Address: address, On: false})
		hi, lo := byte(address>>8), byte(address)
		if want := []byte{0x05, hi, lo, 0xFF, 0x00}; !bytes.Equal(on, want) {
			t.Errorf("ON at %d encodes to % X, want % X", address, on, want)
		}
		if want := []byte{0x05, hi, lo, 0x00, 0x00}; !bytes.Equal(off, want) {
			t.Errorf("OFF at %d encodes to % X, want % X", address, off, want)
		}
	}
}

func TestWriteSingleCoilRequest_responseWithAnotherOutputValueIsAnEchoMismatch(t *testing.T) {
	req := WriteSingleCoilRequest{Address: 172, On: true}
	for _, value := range []uint16{0x0000, 0x0001, 0x00FF, 0xFF01, 0xFFFF} {
		t.Run(fmt.Sprintf("value 0x%04X", value), func(t *testing.T) {
			err := req.CheckResponse(response(0x05, 0x00, 0xAC, byte(value>>8), byte(value)))

			var pe *ProtocolError
			if !errors.As(err, &pe) || pe.Kind != ErrEcho || pe.Field != "output value" {
				t.Errorf("CheckResponse() = %v, want an echo mismatch of the output value", err)
			}
		})
	}
}

func TestWriteMultipleRequests_limits(t *testing.T) {
	kinds := []struct {
		name string
		max  int
		req  func(address uint16, quantity int) writeRequest
	}{
		{"Write Multiple Coils", 1968, func(a uint16, q int) writeRequest {
			return WriteMultipleCoilsRequest{Address: a, Values: make([]bool, q)}
		}},
		{"Write Multiple Registers", 123, func(a uint16, q int) writeRequest {
			return WriteMultipleRegistersRequest{Address: a, Values: make([]uint16, q)}
		}},
	}
	for _, k := range kinds {
		tests := []struct {
			name     string
			address  uint16
			quantity int
			wantErr  error // nil means valid
		}{
			{name: "quantity 0 is rejected", quantity: 0, wantErr: ErrQuantity},
			{name: "quantity 1 is valid", quantity: 1},
			{name: "maximum quantity is valid", quantity: k.max},
			{name: "maximum quantity + 1 is rejected", quantity: k.max + 1, wantErr: ErrQuantity},
			{name: "quantity 65537, 1 as a 16-bit field, is rejected", quantity: 65537, wantErr: ErrQuantity},
			{name: "last address with quantity 1 is valid", address: 0xFFFF, quantity: 1},
			{name: "last address with quantity 2 is rejected", address: 0xFFFF, quantity: 2, wantErr: ErrAddressRange},
			{name: "maximum quantity ending at the last address is valid", address: uint16(TableSize - k.max), quantity: k.max},
			{name: "maximum quantity ending past the last address is rejected", address: uint16(TableSize - k.max + 1), quantity: k.max, wantErr: ErrAddressRange},
		}
		for _, tt := range tests {
			t.Run(k.name+": "+tt.name, func(t *testing.T) {
				req := k.req(tt.address, tt.quantity)

				p, err := req.Encode()

				if !errors.Is(err, tt.wantErr) || !errors.Is(req.Validate(), tt.wantErr) {
					t.Fatalf("Encode() error = %v, Validate() = %v, want %v", err, req.Validate(), tt.wantErr)
				}
				if tt.wantErr == nil {
					if p.Size() > MaxPDUSize || p.ValidateRequest() != nil {
						t.Errorf("encoded request of %d bytes fails ValidateRequest: %v", p.Size(), p.ValidateRequest())
					}
					return
				}
				var pe *ProtocolError
				if p.Function != 0 || p.Data != nil || errors.As(err, &pe) {
					t.Errorf("Encode() = %+v, %v, want no PDU and a request error, not a protocol error", p, err)
				}
				// A response cannot confirm a request that is invalid.
				if err := req.CheckResponse(response(0x0F, 0, 0, 0, 0)); !errors.Is(err, tt.wantErr) {
					t.Errorf("CheckResponse() = %v, want the request error %v", err, tt.wantErr)
				}
			})
		}
	}
}

func TestWriteMultipleCoilsRequest_packing(t *testing.T) {
	ones := func(n int) []bool {
		v := make([]bool, n)
		for i := range v {
			v[i] = true
		}
		return v
	}
	onlyLast := make([]bool, 1968)
	onlyLast[1967] = true
	wantOnlyLast := make([]byte, 246)
	wantOnlyLast[245] = 0x80

	tests := []struct {
		name   string
		values []bool
		want   []byte // byte count and output values
	}{
		{"1 coil ON", ones(1), []byte{0x01, 0x01}},
		{"1 coil OFF", bits("0"), []byte{0x01, 0x00}},
		{"7 coils ON leave the top bit 0", ones(7), []byte{0x01, 0x7F}},
		{"8 coils fill one byte", ones(8), []byte{0x01, 0xFF}},
		{"9 coils ON pad the second byte with 0", ones(9), []byte{0x02, 0xFF, 0x01}},
		{"9 coils, first and last ON", bits("10000000 1"), []byte{0x02, 0x01, 0x01}},
		{"9 coils, only the eighth ON", bits("00000001 0"), []byte{0x02, 0x80, 0x00}},
		{"1968 coils ON fill 246 bytes", ones(1968), append([]byte{246}, bytes.Repeat([]byte{0xFF}, 246)...)},
		{"1968 coils, only the last ON", onlyLast, append([]byte{246}, wantOnlyLast...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := encoded(t, WriteMultipleCoilsRequest{Address: 0, Values: tt.values})

			q := len(tt.values)
			wantPDU := append([]byte{0x0F, 0x00, 0x00, byte(q >> 8), byte(q)}, tt.want...)
			if !bytes.Equal(got, wantPDU) {
				t.Errorf("request PDU = % X, want % X", got, wantPDU)
			}
		})
	}
}

func TestWriteMultipleRegistersRequest_byteOrder(t *testing.T) {
	got := encoded(t, WriteMultipleRegistersRequest{Address: 0x1234, Values: []uint16{0x0000, 0xFFFF, 0xA55A, 0x0102}})

	want := []byte{0x10, 0x12, 0x34, 0x00, 0x04, 0x08, 0x00, 0x00, 0xFF, 0xFF, 0xA5, 0x5A, 0x01, 0x02}
	if !bytes.Equal(got, want) {
		t.Errorf("request PDU = % X, want % X", got, want)
	}
}

func TestWriteRequests_encodingSharesNoMemoryWithTheValues(t *testing.T) {
	coils := []bool{true, false, true}
	registers := []uint16{1, 2, 3}
	pc, _ := WriteMultipleCoilsRequest{Values: coils}.Encode()
	pr, _ := WriteMultipleRegistersRequest{Values: registers}.Encode()
	before := [][]byte{slices.Clone(pc.Data), slices.Clone(pr.Data)}

	coils[0], registers[0] = false, 0xFFFF

	if !bytes.Equal(pc.Data, before[0]) || !bytes.Equal(pr.Data, before[1]) {
		t.Errorf("PDUs changed with the values: % X, % X; want % X, % X", pc.Data, pr.Data, before[0], before[1])
	}
}

func TestWriteRequests_malformedResponses(t *testing.T) {
	coil := WriteSingleCoilRequest{Address: 172, On: true}
	register := WriteSingleRegisterRequest{Address: 1, Value: 3}
	coils := WriteMultipleCoilsRequest{Address: 19, Values: bits("10110011 10")}
	registers := WriteMultipleRegistersRequest{Address: 1, Values: []uint16{0x000A, 0x0102}}
	mask := MaskWriteRegisterRequest{Address: 4, AndMask: 0x00F2, OrMask: 0x0025}
	const maskFields = "reference address, And_Mask and Or_Mask"
	tests := []struct {
		name      string
		req       writeRequest
		resp      PDU
		wantErr   error
		wantField string
	}{
		{"single coil: no data", coil, response(0x05), ErrTruncated, "output address and output value"},
		{"single coil: output value missing", coil, response(0x05, 0x00, 0xAC), ErrTruncated, "output address and output value"},
		{"single coil: half the output value missing", coil, response(0x05, 0x00, 0xAC, 0xFF), ErrTruncated, "output address and output value"},
		{"single coil: trailing byte", coil, response(0x05, 0x00, 0xAC, 0xFF, 0x00, 0x00), ErrTrailingData, "output address and output value"},
		{"single coil: other output address", coil, response(0x05, 0x00, 0xAD, 0xFF, 0x00), ErrEcho, "output address"},
		{"single coil: OFF instead of ON", coil, response(0x05, 0x00, 0xAC, 0x00, 0x00), ErrEcho, "output value"},
		{"single coil: answered by function code 0x06", coil, response(0x06, 0x00, 0xAC, 0xFF, 0x00), ErrFunctionCode, "function code"},
		{"single coil: exception of function code 0x06", coil, response(0x86, 0x02), ErrFunctionCode, "function code"},
		{"single coil: exception response without code", coil, response(0x85), ErrPDUSize, "exception response PDU"},
		{"single coil: exception response of 3 bytes", coil, response(0x85, 0x02, 0x00), ErrPDUSize, "exception response PDU"},
		{"single register: other register address", register, response(0x06, 0x01, 0x01, 0x00, 0x03), ErrEcho, "register address"},
		{"single register: other register value", register, response(0x06, 0x00, 0x01, 0x00, 0x04), ErrEcho, "register value"},
		{"single register: trailing byte", register, response(0x06, 0x00, 0x01, 0x00, 0x03, 0x00), ErrTrailingData, "register address and register value"},
		{"single register: answered by function code 0x05", register, response(0x05, 0x00, 0x01, 0x00, 0x03), ErrFunctionCode, "function code"},
		{"multiple coils: whole request echoed", coils, response(0x0F, 0x00, 0x13, 0x00, 0x0A, 0x02, 0xCD, 0x01), ErrTrailingData, "starting address and quantity of outputs"},
		{"multiple coils: quantity missing", coils, response(0x0F, 0x00, 0x13), ErrTruncated, "starting address and quantity of outputs"},
		{"multiple coils: other starting address", coils, response(0x0F, 0x00, 0x14, 0x00, 0x0A), ErrEcho, "starting address"},
		{"multiple coils: fewer outputs written", coils, response(0x0F, 0x00, 0x13, 0x00, 0x09), ErrEcho, "quantity of outputs"},
		{"multiple coils: more outputs than allowed", coils, response(0x0F, 0x00, 0x13, 0x07, 0xB1), ErrEcho, "quantity of outputs"},
		{"multiple coils: low byte of quantity 1968 only", WriteMultipleCoilsRequest{Values: make([]bool, 1968)}, response(0x0F, 0x00, 0x00, 0x00, 0xB0), ErrEcho, "quantity of outputs"},
		{"multiple coils: answered by function code 0x10", coils, response(0x10, 0x00, 0x13, 0x00, 0x0A), ErrFunctionCode, "function code"},
		{"multiple registers: no data", registers, response(0x10), ErrTruncated, "starting address and quantity of registers"},
		{"multiple registers: whole request echoed", registers, response(0x10, 0x00, 0x01, 0x00, 0x02, 0x04, 0x00, 0x0A, 0x01, 0x02), ErrTrailingData, "starting address and quantity of registers"},
		{"multiple registers: other starting address", registers, response(0x10, 0x00, 0x00, 0x00, 0x02), ErrEcho, "starting address"},
		{"multiple registers: more registers written", registers, response(0x10, 0x00, 0x01, 0x00, 0x03), ErrEcho, "quantity of registers"},
		{"multiple registers: answered by Read Holding Registers", registers, response(0x03, 0x00, 0x01, 0x00, 0x02), ErrFunctionCode, "function code"},
		{"mask write: no data", mask, response(0x16), ErrTruncated, maskFields},
		{"mask write: masks missing", mask, response(0x16, 0x00, 0x04), ErrTruncated, maskFields},
		{"mask write: Or_Mask missing", mask, response(0x16, 0x00, 0x04, 0x00, 0xF2), ErrTruncated, maskFields},
		{"mask write: half the Or_Mask missing", mask, response(0x16, 0x00, 0x04, 0x00, 0xF2, 0x00), ErrTruncated, maskFields},
		{"mask write: trailing byte", mask, response(0x16, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25, 0x00), ErrTrailingData, maskFields},
		{"mask write: new register contents appended", mask, response(0x16, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25, 0x00, 0x17), ErrTrailingData, maskFields},
		{"mask write: other reference address", mask, response(0x16, 0x00, 0x05, 0x00, 0xF2, 0x00, 0x25), ErrEcho, "reference address"},
		{"mask write: other And_Mask", mask, response(0x16, 0x00, 0x04, 0x00, 0xF3, 0x00, 0x25), ErrEcho, "And_Mask"},
		{"mask write: other Or_Mask", mask, response(0x16, 0x00, 0x04, 0x00, 0xF2, 0x80, 0x25), ErrEcho, "Or_Mask"},
		{"mask write: masks swapped", mask, response(0x16, 0x00, 0x04, 0x00, 0x25, 0x00, 0xF2), ErrEcho, "And_Mask"},
		{"mask write: answered like Write Single Register with the result", mask, response(0x16, 0x00, 0x04, 0x00, 0x17), ErrTruncated, maskFields},
		{"mask write: answered by function code 0x06", mask, response(0x06, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25), ErrFunctionCode, "function code"},
		{"mask write: exception of function code 0x17", mask, response(0x97, 0x02), ErrFunctionCode, "function code"},
		{"mask write: exception response without code", mask, response(0x96), ErrPDUSize, "exception response PDU"},
		{"mask write: exception response of 3 bytes", mask, response(0x96, 0x02, 0x00), ErrPDUSize, "exception response PDU"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.CheckResponse(tt.resp)

			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.wantErr) {
				t.Fatalf("CheckResponse() = %v, want a *ProtocolError of kind %v", err, tt.wantErr)
			}
			if pe.Field != tt.wantField || pe.Spec == "" || pe.Detail == "" {
				t.Errorf("ProtocolError = %+v, want field %q, a detail and a citation", pe, tt.wantField)
			}
		})
	}
}

func TestWriteRequests_decodeEveryExceptionCode(t *testing.T) {
	requests := []writeRequest{
		WriteSingleCoilRequest{Address: 172, On: true},
		WriteSingleRegisterRequest{Address: 1, Value: 3},
		WriteMultipleCoilsRequest{Address: 19, Values: bits("10110011 10")},
		WriteMultipleRegistersRequest{Address: 1, Values: []uint16{0x000A, 0x0102}},
		MaskWriteRegisterRequest{Address: 4, AndMask: 0x00F2, OrMask: 0x0025},
	}
	for _, req := range requests {
		p, _ := req.Encode()
		for code := range 256 {
			err := req.CheckResponse(PDU{Function: p.Function | 0x80, Data: []byte{byte(code)}})

			var ee *ExceptionError
			if !errors.As(err, &ee) || *ee != (ExceptionError{Function: p.Function, Code: ExceptionCode(code)}) {
				t.Errorf("function %#02x, exception code %#02x: error = %v, want *ExceptionError with that code", p.Function, code, err)
			}
		}
	}
}

func TestWriteRequests_functionCodes(t *testing.T) {
	// APP §6.5, §6.6, §6.11, §6.12.
	if WriteSingleCoil != 0x05 || WriteSingleRegister != 0x06 || WriteMultipleCoils != 0x0F || WriteMultipleRegisters != 0x10 {
		t.Errorf("function codes = %#02x %#02x %#02x %#02x, want 0x05 0x06 0x0F 0x10",
			WriteSingleCoil, WriteSingleRegister, WriteMultipleCoils, WriteMultipleRegisters)
	}
	if MaxWriteBits != 0x07B0 || MaxWriteRegisters != 0x007B {
		t.Errorf("limits = %d, %d, want 0x07B0, 0x007B", MaxWriteBits, MaxWriteRegisters)
	}
}
