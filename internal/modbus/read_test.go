package modbus

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// bits returns the bit values written in s in address order, one character
// per item; spaces are ignored. It lets expected values be read off the
// specification text independently of the decoder's bit arithmetic.
func bits(s string) []bool {
	var b []bool
	for _, c := range s {
		switch c {
		case '0':
			b = append(b, false)
		case '1':
			b = append(b, true)
		}
	}
	return b
}

// readFunctions lists the four read function codes with their quantity
// limit and whether they read bits.
var readFunctions = []struct {
	fc   FunctionCode
	max  uint16
	bits bool
}{
	{ReadCoils, 2000, true},
	{ReadDiscreteInputs, 2000, true},
	{ReadHoldingRegisters, 125, false},
	{ReadInputRegisters, 125, false},
}

func TestReadRequest_specificationExamples(t *testing.T) {
	t.Run("APP §6.1 reads coils 20-38 from address 19", func(t *testing.T) {
		req := ReadRequest{Function: ReadCoils, Address: 19, Quantity: 19}
		wantPDU := []byte{0x01, 0x00, 0x13, 0x00, 0x13}
		// CD = 1100 1101 holds coils 27..20 MSB first, 6B = 0110 1011
		// coils 35..28, 05 = 0000 0101 coils 38..36; listed here from
		// coil 20 upwards.
		want := bits("10110011 11010110 101")

		assertEncodes(t, req, wantPDU)
		got, deviations, err := req.ParseBits(PDU{Function: 0x01, Data: []byte{0x03, 0xCD, 0x6B, 0x05}})

		if err != nil || !slices.Equal(got, want) || deviations != nil {
			t.Errorf("ParseBits() = %v, %v, %v, want %v, no deviation, nil", got, deviations, err, want)
		}
	})
	t.Run("APP §6.2 reads discrete inputs 197-218 from address 196", func(t *testing.T) {
		req := ReadRequest{Function: ReadDiscreteInputs, Address: 196, Quantity: 22}
		wantPDU := []byte{0x02, 0x00, 0xC4, 0x00, 0x16}
		// AC = 1010 1100 holds inputs 204..197, DB = 1101 1011 inputs
		// 212..205, 35 = 0011 0101 inputs 218..213.
		want := bits("00110101 11011011 101011")

		assertEncodes(t, req, wantPDU)
		got, deviations, err := req.ParseBits(PDU{Function: 0x02, Data: []byte{0x03, 0xAC, 0xDB, 0x35}})

		if err != nil || !slices.Equal(got, want) || deviations != nil {
			t.Errorf("ParseBits() = %v, %v, %v, want %v, no deviation, nil", got, deviations, err, want)
		}
	})
	t.Run("APP §6.3 reads holding registers 108-110 from address 107", func(t *testing.T) {
		req := ReadRequest{Function: ReadHoldingRegisters, Address: 107, Quantity: 3}
		wantPDU := []byte{0x03, 0x00, 0x6B, 0x00, 0x03}
		want := []uint16{555, 0, 100}

		assertEncodes(t, req, wantPDU)
		got, err := req.ParseRegisters(PDU{Function: 0x03, Data: []byte{0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64}})

		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseRegisters() = %v, %v, want %v, nil", got, err, want)
		}
	})
	t.Run("APP §6.4 reads input register 9 from address 8", func(t *testing.T) {
		req := ReadRequest{Function: ReadInputRegisters, Address: 8, Quantity: 1}
		wantPDU := []byte{0x04, 0x00, 0x08, 0x00, 0x01}
		want := []uint16{10}

		assertEncodes(t, req, wantPDU)
		got, err := req.ParseRegisters(PDU{Function: 0x04, Data: []byte{0x02, 0x00, 0x0A}})

		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseRegisters() = %v, %v, want %v, nil", got, err, want)
		}
	})
	t.Run("APP §7 example decodes to Illegal Data Address", func(t *testing.T) {
		req := ReadRequest{Function: ReadCoils, Address: 1185, Quantity: 1}
		wantPDU := []byte{0x01, 0x04, 0xA1, 0x00, 0x01}

		assertEncodes(t, req, wantPDU)
		got, _, err := req.ParseBits(PDU{Function: 0x81, Data: []byte{0x02}})

		var ee *ExceptionError
		if !errors.As(err, &ee) || *ee != (ExceptionError{Function: ReadCoils, Code: IllegalDataAddress}) || got != nil {
			t.Errorf("ParseBits() = %v, %v, want no values and exception 02 for function 01", got, err)
		}
	})
}

func assertEncodes(t *testing.T, req ReadRequest, want []byte) {
	t.Helper()
	p, err := req.Encode()
	if err != nil {
		t.Fatalf("%+v.Encode() error = %v", req, err)
	}
	got, err := p.MarshalBinary()
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%+v encodes to % X, %v, want % X", req, got, err, want)
	}
}

func TestReadRequest_limits(t *testing.T) {
	for _, f := range readFunctions {
		tests := []struct {
			name     string
			address  uint16
			quantity uint16
			wantErr  error // nil means valid
		}{
			{name: "quantity 0 is rejected", address: 0, quantity: 0, wantErr: ErrQuantity},
			{name: "quantity 1 is valid", address: 0, quantity: 1},
			{name: "maximum quantity is valid", address: 0, quantity: f.max},
			{name: "maximum quantity + 1 is rejected", address: 0, quantity: f.max + 1, wantErr: ErrQuantity},
			{name: "quantity 0xFFFF is rejected", address: 0, quantity: 0xFFFF, wantErr: ErrQuantity},
			{name: "last address with quantity 1 is valid", address: 0xFFFF, quantity: 1},
			{name: "last address with quantity 2 is rejected", address: 0xFFFF, quantity: 2, wantErr: ErrAddressRange},
			{name: "maximum quantity ending at the last address is valid", address: uint16(TableSize - int(f.max)), quantity: f.max},
			{name: "maximum quantity ending past the last address is rejected", address: uint16(TableSize - int(f.max) + 1), quantity: f.max, wantErr: ErrAddressRange},
		}
		for _, tt := range tests {
			t.Run(fmt.Sprintf("FC 0x%02X: %s", byte(f.fc), tt.name), func(t *testing.T) {
				req := ReadRequest{Function: f.fc, Address: tt.address, Quantity: tt.quantity}

				p, err := req.Encode()

				if !errors.Is(err, tt.wantErr) || !errors.Is(req.Validate(), tt.wantErr) {
					t.Fatalf("Encode() error = %v, Validate() = %v, want %v", err, req.Validate(), tt.wantErr)
				}
				if tt.wantErr != nil {
					var pe *ProtocolError
					if p.Function != 0 || p.Data != nil || errors.As(err, &pe) {
						t.Errorf("Encode() = %+v, %v, want no PDU and a request error, not a protocol error", p, err)
					}
					return
				}
				want := PDU{Function: f.fc, Data: []byte{byte(tt.address >> 8), byte(tt.address), byte(tt.quantity >> 8), byte(tt.quantity)}}
				if p.Function != want.Function || !bytes.Equal(p.Data, want.Data) {
					t.Errorf("Encode() = %+v, want %+v", p, want)
				}
				if err := p.ValidateRequest(); err != nil {
					t.Errorf("encoded PDU fails ValidateRequest: %v", err)
				}
			})
		}
	}
}

func TestReadRequest_rejectsOtherFunctionCodes(t *testing.T) {
	for _, fc := range []FunctionCode{0x00, 0x05, 0x06, 0x17, 0x81, 0x83} {
		req := ReadRequest{Function: fc, Quantity: 1}
		if _, err := req.Encode(); !errors.Is(err, ErrFunctionCode) {
			t.Errorf("Encode() with function code %#02x error = %v, want %v", fc, err, ErrFunctionCode)
		}
		if _, _, err := req.ParseBits(PDU{Function: fc, Data: []byte{0x01, 0x01}}); !errors.Is(err, ErrFunctionCode) {
			t.Errorf("ParseBits() with function code %#02x error = %v, want %v", fc, err, ErrFunctionCode)
		}
		if _, err := req.ParseRegisters(PDU{Function: fc, Data: []byte{0x02, 0x00, 0x01}}); !errors.Is(err, ErrFunctionCode) {
			t.Errorf("ParseRegisters() with function code %#02x error = %v, want %v", fc, err, ErrFunctionCode)
		}
	}
}

func TestReadRequest_parserMustMatchTheFunctionCode(t *testing.T) {
	t.Run("ParseBits refuses a register request", func(t *testing.T) {
		req := ReadRequest{Function: ReadHoldingRegisters, Quantity: 1}
		_, _, err := req.ParseBits(PDU{Function: 0x03, Data: []byte{0x02, 0x00, 0x01}})
		var pe *ProtocolError
		if !errors.Is(err, ErrFunctionCode) || errors.As(err, &pe) {
			t.Errorf("ParseBits() error = %v, want a usage error wrapping %v", err, ErrFunctionCode)
		}
	})
	t.Run("ParseRegisters refuses a bit request", func(t *testing.T) {
		req := ReadRequest{Function: ReadCoils, Quantity: 1}
		_, err := req.ParseRegisters(PDU{Function: 0x01, Data: []byte{0x01, 0x01}})
		var pe *ProtocolError
		if !errors.Is(err, ErrFunctionCode) || errors.As(err, &pe) {
			t.Errorf("ParseRegisters() error = %v, want a usage error wrapping %v", err, ErrFunctionCode)
		}
	})
	t.Run("an invalid request is not used to decode", func(t *testing.T) {
		req := ReadRequest{Function: ReadCoils, Quantity: 0}
		if _, _, err := req.ParseBits(PDU{Function: 0x01, Data: []byte{0x00}}); !errors.Is(err, ErrQuantity) {
			t.Errorf("ParseBits() error = %v, want %v", err, ErrQuantity)
		}
	})
}

func TestReadRequest_ParseBits_packing(t *testing.T) {
	tests := []struct {
		name     string
		quantity uint16
		data     []byte // after the byte count
		want     []bool
	}{
		{name: "quantity 1 uses bit 0 of one byte", quantity: 1, data: []byte{0x01}, want: bits("1")},
		{name: "quantity 7 uses bits 0-6 of one byte", quantity: 7, data: []byte{0x41}, want: bits("1000001")},
		{name: "quantity 8 fills one byte, MSB is the last item", quantity: 8, data: []byte{0x80}, want: bits("00000001")},
		{name: "quantity 9 continues in bit 0 of the second byte", quantity: 9, data: []byte{0x00, 0x01}, want: bits("00000000 1")},
		{name: "quantity 16 fills two bytes in order", quantity: 16, data: []byte{0x0F, 0xF0}, want: bits("11110000 00001111")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := ReadRequest{Function: ReadCoils, Quantity: tt.quantity}
			resp := PDU{Function: ReadCoils, Data: append([]byte{byte(len(tt.data))}, tt.data...)}

			got, deviations, err := req.ParseBits(resp)

			if err != nil || !slices.Equal(got, tt.want) || deviations != nil {
				t.Errorf("ParseBits(% X) = %v, %v, %v, want %v, no deviation, nil", resp.Data, got, deviations, err, tt.want)
			}
		})
	}

	t.Run("quantity 2000 reads 250 bytes and puts item 1999 in bit 7 of the last", func(t *testing.T) {
		req := ReadRequest{Function: ReadDiscreteInputs, Quantity: 2000}
		data := make([]byte, 1+250)
		data[0] = 250
		data[1] = 0x01   // item 0
		data[250] = 0x80 // item 1999
		want := make([]bool, 2000)
		want[0], want[1999] = true, true

		got, deviations, err := req.ParseBits(PDU{Function: ReadDiscreteInputs, Data: data})

		if err != nil || !slices.Equal(got, want) || deviations != nil {
			t.Errorf("ParseBits() error = %v, deviations = %v, values equal = %v", err, deviations, slices.Equal(got, want))
		}
	})
}

func TestReadRequest_ParseBits_byteCountForQuantity(t *testing.T) {
	for quantity, want := range map[uint16]byte{1: 1, 7: 1, 8: 1, 9: 2, 16: 2, 17: 3, 1999: 250, 2000: 250} {
		req := ReadRequest{Function: ReadCoils, Quantity: quantity}
		resp := PDU{Function: ReadCoils, Data: append([]byte{want}, make([]byte, want)...)}
		if _, _, err := req.ParseBits(resp); err != nil {
			t.Errorf("quantity %d: byte count %d rejected: %v", quantity, want, err)
		}
		resp = PDU{Function: ReadCoils, Data: append([]byte{want + 1}, make([]byte, want+1)...)}
		if _, _, err := req.ParseBits(resp); !errors.Is(err, ErrByteCount) {
			t.Errorf("quantity %d: byte count %d error = %v, want %v", quantity, want+1, err, ErrByteCount)
		}
	}
}

func TestReadRequest_ParseBits_paddingDeviation(t *testing.T) {
	tests := []struct {
		name          string
		quantity      uint16
		data          []byte
		want          []bool
		wantDeviation bool
	}{
		{name: "zero padding is no deviation", quantity: 3, data: []byte{0x05}, want: bits("101")},
		{name: "padding bit set above one item", quantity: 1, data: []byte{0xFF}, want: bits("1"), wantDeviation: true},
		{name: "only bit 7 set above seven items", quantity: 7, data: []byte{0x80}, want: bits("0000000"), wantDeviation: true},
		{name: "padding bit set in the second byte", quantity: 9, data: []byte{0x00, 0x02}, want: bits("00000000 0"), wantDeviation: true},
		{name: "a full last byte has no padding", quantity: 8, data: []byte{0xFF}, want: bits("11111111")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := ReadRequest{Function: ReadDiscreteInputs, Quantity: tt.quantity}
			resp := PDU{Function: ReadDiscreteInputs, Data: append([]byte{byte(len(tt.data))}, tt.data...)}

			got, deviations, err := req.ParseBits(resp)

			if err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("ParseBits(% X) = %v, %v, want %v, nil", resp.Data, got, err, tt.want)
			}
			if !tt.wantDeviation {
				if deviations != nil {
					t.Errorf("deviations = %v, want none", deviations)
				}
				return
			}
			want := ProtocolDeviation{Field: "input status padding", Spec: "APP §6.2"}
			if len(deviations) != 1 || deviations[0].Field != want.Field || deviations[0].Spec != want.Spec || deviations[0].Detail == "" {
				t.Errorf("deviations = %v, want one %q deviation citing %s", deviations, want.Field, want.Spec)
			}
		})
	}
}

func TestReadRequest_ParseRegisters_byteOrder(t *testing.T) {
	t.Run("high byte comes first (APP §4.2)", func(t *testing.T) {
		req := ReadRequest{Function: ReadHoldingRegisters, Quantity: 2}

		got, err := req.ParseRegisters(PDU{Function: ReadHoldingRegisters, Data: []byte{0x04, 0x12, 0x34, 0xFF, 0x00}})

		if want := []uint16{0x1234, 0xFF00}; err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseRegisters() = %#04x, %v, want %#04x, nil", got, err, want)
		}
	})
	t.Run("registers are not combined or reordered", func(t *testing.T) {
		req := ReadRequest{Function: ReadInputRegisters, Quantity: 2}

		// 0x41200000 is the IEEE 754 float 10.0 split over two registers;
		// the codec must return the two raw words.
		got, err := req.ParseRegisters(PDU{Function: ReadInputRegisters, Data: []byte{0x04, 0x41, 0x20, 0x00, 0x00}})

		if want := []uint16{0x4120, 0x0000}; err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseRegisters() = %#04x, %v, want %#04x, nil", got, err, want)
		}
	})
	t.Run("quantity 125 reads 250 bytes in a PDU of 252 bytes", func(t *testing.T) {
		req := ReadRequest{Function: ReadHoldingRegisters, Quantity: 125}
		data := []byte{250}
		want := make([]uint16, 125)
		for i := range want {
			want[i] = uint16(i)<<8 | 0xA0
			data = append(data, byte(i), 0xA0)
		}
		resp := PDU{Function: ReadHoldingRegisters, Data: data}

		got, err := req.ParseRegisters(resp)

		if err != nil || !slices.Equal(got, want) || resp.Size() != 252 {
			t.Errorf("ParseRegisters() error = %v, values equal = %v, PDU size %d", err, slices.Equal(got, want), resp.Size())
		}
	})
}

func TestReadRequest_malformedResponses(t *testing.T) {
	coils := ReadRequest{Function: ReadCoils, Quantity: 10}               // byte count 2
	registers := ReadRequest{Function: ReadHoldingRegisters, Quantity: 2} // byte count 4
	tests := []struct {
		name    string
		req     ReadRequest
		resp    PDU
		wantErr error
	}{
		{name: "coils: other function code", req: coils, resp: PDU{Function: 0x02, Data: []byte{0x02, 0x00, 0x00}}, wantErr: ErrFunctionCode},
		{name: "coils: exception of another function code", req: coils, resp: PDU{Function: 0x82, Data: []byte{0x02}}, wantErr: ErrFunctionCode},
		{name: "coils: byte count missing", req: coils, resp: PDU{Function: 0x01}, wantErr: ErrTruncated},
		{name: "coils: byte count 0", req: coils, resp: PDU{Function: 0x01, Data: []byte{0x00}}, wantErr: ErrByteCount},
		{name: "coils: byte count too small, data consistent with it", req: coils, resp: PDU{Function: 0x01, Data: []byte{0x01, 0xFF}}, wantErr: ErrByteCount},
		{name: "coils: byte count too large, data consistent with it", req: coils, resp: PDU{Function: 0x01, Data: []byte{0x03, 0x00, 0x00, 0x00}}, wantErr: ErrByteCount},
		{name: "coils: data truncated", req: coils, resp: PDU{Function: 0x01, Data: []byte{0x02, 0xFF}}, wantErr: ErrTruncated},
		{name: "coils: trailing byte", req: coils, resp: PDU{Function: 0x01, Data: []byte{0x02, 0xFF, 0x03, 0x00}}, wantErr: ErrTrailingData},
		{name: "coils: exception response without code", req: coils, resp: PDU{Function: 0x81}, wantErr: ErrPDUSize},
		{name: "coils: exception response with 2 bytes of data", req: coils, resp: PDU{Function: 0x81, Data: []byte{0x02, 0x00}}, wantErr: ErrPDUSize},
		{name: "registers: other function code", req: registers, resp: PDU{Function: 0x04, Data: []byte{0x04, 0, 0, 0, 0}}, wantErr: ErrFunctionCode},
		{name: "registers: exception of another function code", req: registers, resp: PDU{Function: 0x84, Data: []byte{0x02}}, wantErr: ErrFunctionCode},
		{name: "registers: byte count missing", req: registers, resp: PDU{Function: 0x03}, wantErr: ErrTruncated},
		{name: "registers: byte count of one register", req: registers, resp: PDU{Function: 0x03, Data: []byte{0x02, 0x12, 0x34}}, wantErr: ErrByteCount},
		{name: "registers: odd byte count", req: registers, resp: PDU{Function: 0x03, Data: []byte{0x03, 0x12, 0x34, 0x56}}, wantErr: ErrByteCount},
		{name: "registers: byte count of three registers", req: registers, resp: PDU{Function: 0x03, Data: []byte{0x06, 0, 0, 0, 0, 0, 0}}, wantErr: ErrByteCount},
		{name: "registers: half a register missing", req: registers, resp: PDU{Function: 0x03, Data: []byte{0x04, 0x12, 0x34, 0x56}}, wantErr: ErrTruncated},
		{name: "registers: no register data", req: registers, resp: PDU{Function: 0x03, Data: []byte{0x04}}, wantErr: ErrTruncated},
		{name: "registers: trailing byte", req: registers, resp: PDU{Function: 0x03, Data: []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A}}, wantErr: ErrTrailingData},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			var gotValues bool
			if tt.req.Function == ReadCoils {
				var values []bool
				var deviations []ProtocolDeviation
				values, deviations, err = tt.req.ParseBits(tt.resp)
				gotValues = values != nil || deviations != nil
			} else {
				var values []uint16
				values, err = tt.req.ParseRegisters(tt.resp)
				gotValues = values != nil
			}

			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v (%T), want *ProtocolError of kind %v", err, err, tt.wantErr)
			}
			if gotValues {
				t.Errorf("values returned together with %v", err)
			}
			if pe.Field == "" || pe.Detail == "" || pe.Spec == "" {
				t.Errorf("protocol error %+v lacks field, detail or rule", pe)
			}
		})
	}
}

func TestReadRequest_exceptionResponsesCarryNoValues(t *testing.T) {
	for _, f := range readFunctions {
		req := ReadRequest{Function: f.fc, Quantity: 1}
		resp := PDU{Function: f.fc | 0x80, Data: []byte{byte(ServerDeviceFailure)}}
		var err error
		var gotValues bool
		if f.bits {
			values, deviations, perr := req.ParseBits(resp)
			err, gotValues = perr, values != nil || deviations != nil
		} else {
			values, perr := req.ParseRegisters(resp)
			err, gotValues = perr, values != nil
		}
		var ee *ExceptionError
		if !errors.As(err, &ee) || ee.Function != f.fc || ee.Code != ServerDeviceFailure || gotValues {
			t.Errorf("function %#02x: error = %v, values returned = %v, want exception 04 and no values", f.fc, err, gotValues)
		}
	}
}
