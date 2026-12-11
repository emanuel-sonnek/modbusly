package modbus

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// encodedReadWrite returns the encoded request PDU of r, failing the test
// on error.
func encodedReadWrite(t *testing.T, r ReadWriteMultipleRegistersRequest) []byte {
	t.Helper()
	p, err := r.Encode()
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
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

func TestReadWriteMultipleRegistersRequest_specificationExample(t *testing.T) {
	// APP §6.17: read six registers starting at register 4 (address 3),
	// write three registers starting at register 15 (address 14).
	req := ReadWriteMultipleRegistersRequest{
		ReadAddress:  3,
		ReadQuantity: 6,
		WriteAddress: 14,
		WriteValues:  []uint16{0x00FF, 0x00FF, 0x00FF},
	}
	wantPDU := []byte{
		0x17,
		0x00, 0x03, // read starting address
		0x00, 0x06, // quantity to read
		0x00, 0x0E, // write starting address
		0x00, 0x03, // quantity to write
		0x06,                               // write byte count
		0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, // write registers value
	}
	resp := response(0x17, 0x0C,
		0x00, 0xFE, 0x0A, 0xCD, 0x00, 0x01, 0x00, 0x03, 0x00, 0x0D, 0x00, 0xFF)

	if err := req.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil", err)
	}
	if got := encodedReadWrite(t, req); !bytes.Equal(got, wantPDU) {
		t.Errorf("request PDU = % X, want % X", got, wantPDU)
	}
	values, err := req.ParseRegisters(resp)
	if want := []uint16{0x00FE, 0x0ACD, 0x0001, 0x0003, 0x000D, 0x00FF}; err != nil || !slices.Equal(values, want) {
		t.Errorf("ParseRegisters() = %#04x, %v; want %#04x", values, err, want)
	}
}

func TestReadWriteMultipleRegistersRequest_limitsAreIndependent(t *testing.T) {
	req := func(readAddress uint16, readQuantity int, writeAddress uint16, writeQuantity int) ReadWriteMultipleRegistersRequest {
		return ReadWriteMultipleRegistersRequest{
			ReadAddress: readAddress, ReadQuantity: uint16(readQuantity),
			WriteAddress: writeAddress, WriteValues: make([]uint16, writeQuantity),
		}
	}
	tests := []struct {
		name    string
		req     ReadWriteMultipleRegistersRequest
		wantErr error // nil means valid
	}{
		{"one register each way", req(0, 1, 0, 1), nil},
		{"both maxima: read 125, write 121", req(0, 125, 0, 121), nil},
		{"read 0 is rejected", req(0, 0, 0, 1), ErrQuantity},
		{"read 126 is rejected", req(0, 126, 0, 1), ErrQuantity},
		{"read 0xFFFF is rejected", req(0, 0xFFFF, 0, 1), ErrQuantity},
		{"write 0 is rejected", req(0, 1, 0, 0), ErrQuantity},
		{"write 122 is rejected although reads allow 125", req(0, 1, 0, 122), ErrQuantity},
		{"write 125 is rejected", req(0, 125, 0, 125), ErrQuantity},
		{"read 122 to 125 is valid although writes allow 121", req(0, 122, 0, 121), nil},
		{"write 65537, 1 as a 16-bit field, is rejected", req(0, 1, 0, 65537), ErrQuantity},
		{"read 1 at the last address is valid", req(0xFFFF, 1, 0, 1), nil},
		{"read 2 at the last address is rejected", req(0xFFFF, 2, 0, 1), ErrAddressRange},
		{"write 1 at the last address is valid", req(0, 1, 0xFFFF, 1), nil},
		{"write 2 at the last address is rejected", req(0, 1, 0xFFFF, 2), ErrAddressRange},
		{"read 125 ending at the last address is valid", req(TableSize-125, 125, 0, 1), nil},
		{"read 125 ending past the last address is rejected", req(TableSize-124, 125, 0, 1), ErrAddressRange},
		{"write 121 ending at the last address is valid", req(0, 1, TableSize-121, 121), nil},
		{"write 121 ending past the last address is rejected", req(0, 1, TableSize-120, 121), ErrAddressRange},
		{"a valid write does not excuse an invalid read", req(0xFFFF, 2, 0, 121), ErrAddressRange},
		{"a valid read does not excuse an invalid write", req(0, 125, 0xFFFF, 2), ErrAddressRange},
		{"identical ranges are valid", req(100, 121, 100, 121), nil},
		{"overlapping ranges are valid", req(100, 20, 110, 20), nil},
		// APP Figure 27 checks the quantities before the addresses.
		{"a quantity error is reported before an address error", req(0xFFFF, 2, 0, 0), ErrQuantity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := tt.req.Encode()

			if !errors.Is(err, tt.wantErr) || !errors.Is(tt.req.Validate(), tt.wantErr) {
				t.Fatalf("Encode() error = %v, Validate() = %v, want %v", err, tt.req.Validate(), tt.wantErr)
			}
			if tt.wantErr == nil {
				if want := 10 + 2*len(tt.req.WriteValues); p.Size() != want || p.ValidateRequest() != nil {
					t.Errorf("encoded request of %d bytes, want %d; ValidateRequest: %v", p.Size(), want, p.ValidateRequest())
				}
				return
			}
			var pe *ProtocolError
			if p.Function != 0 || p.Data != nil || errors.As(err, &pe) {
				t.Errorf("Encode() = %+v, %v, want no PDU and a request error, not a protocol error", p, err)
			}
			// A response cannot be decoded for a request that is invalid.
			values, err := tt.req.ParseRegisters(response(0x17, 0x02, 0x00, 0x00))
			if values != nil || !errors.Is(err, tt.wantErr) {
				t.Errorf("ParseRegisters() = %v, %v, want the request error %v", values, err, tt.wantErr)
			}
		})
	}
}

func TestReadWriteMultipleRegistersRequest_largestPDUsFit(t *testing.T) {
	values := make([]uint16, MaxReadWriteWriteRegisters)
	for i := range values {
		values[i] = uint16(0xA500 + i)
	}
	req := ReadWriteMultipleRegistersRequest{ReadAddress: 0, ReadQuantity: MaxReadWriteReadRegisters, WriteAddress: 0, WriteValues: values}

	got := encodedReadWrite(t, req)

	if len(got) != 252 || got[9] != 242 {
		t.Errorf("request has %d bytes and write byte count %d, want 252 and 242", len(got), got[9])
	}
	resp := append([]byte{0x17, 250}, make([]byte, 250)...)
	if _, err := ParseResponse(resp); err != nil {
		t.Fatalf("ParseResponse of the largest response: %v", err)
	}
	if v, err := req.ParseRegisters(response(resp...)); err != nil || len(v) != 125 {
		t.Errorf("ParseRegisters() = %d values, %v; want 125", len(v), err)
	}
}

func TestReadWriteMultipleRegistersRequest_byteOrder(t *testing.T) {
	req := ReadWriteMultipleRegistersRequest{
		ReadAddress: 0x1234, ReadQuantity: 0x0002, WriteAddress: 0xABCD,
		WriteValues: []uint16{0x0000, 0xFFFF, 0xA55A, 0x0102},
	}
	want := []byte{0x17, 0x12, 0x34, 0x00, 0x02, 0xAB, 0xCD, 0x00, 0x04, 0x08,
		0x00, 0x00, 0xFF, 0xFF, 0xA5, 0x5A, 0x01, 0x02}

	if got := encodedReadWrite(t, req); !bytes.Equal(got, want) {
		t.Errorf("request PDU = % X, want % X", got, want)
	}
	values, err := req.ParseRegisters(response(0x17, 0x04, 0x80, 0x01, 0x01, 0x80))
	if want := []uint16{0x8001, 0x0180}; err != nil || !slices.Equal(values, want) {
		t.Errorf("ParseRegisters() = %#04x, %v; want %#04x", values, err, want)
	}
}

func TestReadWriteMultipleRegistersRequest_encodingSharesNoMemoryWithTheValues(t *testing.T) {
	values := []uint16{1, 2, 3}
	p, _ := ReadWriteMultipleRegistersRequest{ReadQuantity: 1, WriteValues: values}.Encode()
	before := slices.Clone(p.Data)

	values[0] = 0xFFFF

	if !bytes.Equal(p.Data, before) {
		t.Errorf("PDU changed with the values: % X, want % X", p.Data, before)
	}
}

func TestReadWriteMultipleRegistersRequest_malformedResponses(t *testing.T) {
	// Reads 2 registers from address 3, writes 3 to address 14.
	req := ReadWriteMultipleRegistersRequest{ReadAddress: 3, ReadQuantity: 2, WriteAddress: 14, WriteValues: []uint16{1, 2, 3}}
	tests := []struct {
		name      string
		resp      PDU
		wantErr   error
		wantField string
	}{
		{"no byte count", response(0x17), ErrTruncated, "byte count"},
		{"byte count 0", response(0x17, 0x00), ErrByteCount, "byte count"},
		{"byte count of the quantity to write", response(0x17, 0x06, 0, 1, 0, 2, 0, 3), ErrByteCount, "byte count"},
		{"byte count of one register less", response(0x17, 0x02, 0x00, 0x01), ErrByteCount, "byte count"},
		{"odd byte count", response(0x17, 0x03, 0x00, 0x01, 0x00), ErrByteCount, "byte count"},
		{"byte count equal to the read quantity", response(0x17, 0x02, 0x00, 0x01, 0x00, 0x02), ErrByteCount, "byte count"},
		{"values truncated", response(0x17, 0x04, 0x00, 0x01, 0x00), ErrTruncated, "read registers value"},
		{"values missing", response(0x17, 0x04), ErrTruncated, "read registers value"},
		{"trailing byte", response(0x17, 0x04, 0x00, 0x01, 0x00, 0x02, 0x00), ErrTrailingData, "read registers value"},
		{"answered like Write Multiple Registers", response(0x17, 0x00, 0x0E, 0x00, 0x03), ErrByteCount, "byte count"},
		{"request echoed", response(0x17, 0x00, 0x03, 0x00, 0x02, 0x00, 0x0E, 0x00, 0x03, 0x06, 0, 1, 0, 2, 0, 3), ErrByteCount, "byte count"},
		{"answered by Read Holding Registers", response(0x03, 0x04, 0x00, 0x01, 0x00, 0x02), ErrFunctionCode, "function code"},
		{"answered by Write Multiple Registers", response(0x10, 0x00, 0x0E, 0x00, 0x03), ErrFunctionCode, "function code"},
		{"exception of Read Holding Registers", response(0x83, 0x02), ErrFunctionCode, "function code"},
		{"exception of Write Multiple Registers", response(0x90, 0x02), ErrFunctionCode, "function code"},
		{"exception response without code", response(0x97), ErrPDUSize, "exception response PDU"},
		{"exception response of 3 bytes", response(0x97, 0x02, 0x00), ErrPDUSize, "exception response PDU"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values, err := req.ParseRegisters(tt.resp)

			if values != nil {
				t.Errorf("values %v returned with a malformed response", values)
			}
			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.wantErr) {
				t.Fatalf("ParseRegisters() = %v, want a *ProtocolError of kind %v", err, tt.wantErr)
			}
			if pe.Field != tt.wantField || pe.Spec == "" || pe.Detail == "" {
				t.Errorf("ProtocolError = %+v, want field %q, a detail and a citation", pe, tt.wantField)
			}
		})
	}
}

func TestReadWriteMultipleRegistersRequest_decodeEveryExceptionCode(t *testing.T) {
	req := ReadWriteMultipleRegistersRequest{ReadAddress: 3, ReadQuantity: 6, WriteAddress: 14, WriteValues: []uint16{0xFF}}
	for code := range 256 {
		values, err := req.ParseRegisters(PDU{Function: 0x97, Data: []byte{byte(code)}})

		var ee *ExceptionError
		if values != nil || !errors.As(err, &ee) || *ee != (ExceptionError{Function: ReadWriteMultipleRegisters, Code: ExceptionCode(code)}) {
			t.Errorf("exception code %#02x: %v, %v; want no values and *ExceptionError with that code", code, values, err)
		}
	}
}

func TestReadWriteMultipleRegistersRequest_functionCodeAndLimits(t *testing.T) {
	// APP §6.17.
	if ReadWriteMultipleRegisters != 0x17 {
		t.Errorf("ReadWriteMultipleRegisters = %#02x, want 0x17", ReadWriteMultipleRegisters)
	}
	if MaxReadWriteReadRegisters != 0x007D || MaxReadWriteWriteRegisters != 0x0079 {
		t.Errorf("limits = %d, %d, want 0x007D, 0x0079", MaxReadWriteReadRegisters, MaxReadWriteWriteRegisters)
	}
}
