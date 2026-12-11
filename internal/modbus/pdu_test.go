package modbus

import (
	"bytes"
	"errors"
	"testing"
)

// filled returns a PDU of size bytes with function code fc.
func filled(fc FunctionCode, size int) []byte {
	b := bytes.Repeat([]byte{0xA5}, size)
	if size > 0 {
		b[0] = byte(fc)
	}
	return b
}

func TestParseResponse_specificationExamples(t *testing.T) {
	tests := []struct {
		name     string
		pdu      []byte
		function FunctionCode
		data     []byte
	}{
		{
			// APP §6.3: read holding registers 108-110, values 0x022B, 0, 0x64.
			name:     "normal response of APP §6.3 is split into function code and data",
			pdu:      []byte{0x03, 0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64},
			function: 0x03,
			data:     []byte{0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64},
		},
		{
			// APP §7: Read Coils answered with exception code 02.
			name:     "exception response of APP §7 is split into function code and exception code",
			pdu:      []byte{0x81, 0x02},
			function: 0x81,
			data:     []byte{0x02},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseResponse(tt.pdu)
			if err != nil {
				t.Fatalf("ParseResponse(% X) error = %v", tt.pdu, err)
			}
			if got.Function != tt.function || !bytes.Equal(got.Data, tt.data) {
				t.Errorf("ParseResponse(% X) = {%#02x % X}, want {%#02x % X}", tt.pdu, got.Function, got.Data, tt.function, tt.data)
			}
		})
	}
}

func TestParseResponse_limits(t *testing.T) {
	tests := []struct {
		name    string
		pdu     []byte
		wantErr error // nil means accepted
	}{
		{name: "empty PDU is rejected", pdu: nil, wantErr: ErrPDUSize},
		{name: "function code without data is accepted", pdu: []byte{0x03}},
		{name: "PDU of 253 bytes is accepted", pdu: filled(0x03, 253)},
		{name: "PDU of 254 bytes is rejected", pdu: filled(0x03, 254), wantErr: ErrPDUSize},
		{name: "function code 0 is rejected", pdu: []byte{0x00, 0x01}, wantErr: ErrFunctionCode},
		{name: "exception response for function code 0 is rejected", pdu: []byte{0x80, 0x01}, wantErr: ErrFunctionCode},
		{name: "function code 127 is accepted", pdu: []byte{0x7F, 0x00}},
		{name: "exception response of 1 byte is rejected", pdu: []byte{0x83}, wantErr: ErrPDUSize},
		{name: "exception response of 3 bytes is rejected", pdu: []byte{0x83, 0x02, 0x00}, wantErr: ErrPDUSize},
		{name: "exception response with function code 0xFF is accepted", pdu: []byte{0xFF, 0x01}},
		{name: "undocumented exception code is left to the caller", pdu: []byte{0x83, 0x00}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseResponse(tt.pdu)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("ParseResponse(% X) error = %v, want nil", tt.pdu, err)
				}
				return
			}
			var pe *ProtocolError
			if !errors.As(err, &pe) {
				t.Fatalf("ParseResponse(% X) error = %v (%T), want *ProtocolError", tt.pdu, err, err)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ParseResponse(% X) error = %v, want kind %v", tt.pdu, err, tt.wantErr)
			}
		})
	}
}

func TestParseResponse_dataCannotOverwriteInput(t *testing.T) {
	buf := []byte{0x06, 0x00, 0x01, 0x00, 0x02, 0xEE}
	p, err := ParseResponse(buf[:5])
	if err != nil {
		t.Fatalf("ParseResponse() error = %v", err)
	}

	_ = append(p.Data, 0xFF)

	if buf[5] != 0xEE {
		t.Errorf("appending to Data overwrote the byte after the PDU: got %#02x, want 0xEE", buf[5])
	}
}

func TestPDU_MarshalBinary(t *testing.T) {
	t.Run("request of APP §6.3 encodes byte for byte", func(t *testing.T) {
		p := PDU{Function: 0x03, Data: []byte{0x00, 0x6B, 0x00, 0x03}}
		want := []byte{0x03, 0x00, 0x6B, 0x00, 0x03}

		got, err := p.MarshalBinary()

		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("MarshalBinary() = % X, %v, want % X, nil", got, err, want)
		}
	})

	tests := []struct {
		name    string
		pdu     PDU
		wantErr error
	}{
		{name: "PDU of 253 bytes encodes", pdu: PDU{Function: 0x10, Data: make([]byte, 252)}},
		{name: "PDU of 254 bytes cannot be built", pdu: PDU{Function: 0x10, Data: make([]byte, 253)}, wantErr: ErrPDUSize},
		{name: "function code 0 cannot be built", pdu: PDU{Function: 0}, wantErr: ErrFunctionCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.pdu.MarshalBinary()
			if tt.wantErr == nil {
				if err != nil || len(got) != tt.pdu.Size() {
					t.Errorf("MarshalBinary() = %d bytes, %v, want %d bytes, nil", len(got), err, tt.pdu.Size())
				}
				return
			}
			if !errors.Is(err, tt.wantErr) || got != nil {
				t.Errorf("MarshalBinary() = % X, %v, want nil, %v", got, err, tt.wantErr)
			}
		})
	}
}

func TestPDU_AppendBinary_leavesBufferUnchangedOnError(t *testing.T) {
	prefix := []byte{0xAA, 0xBB}
	p := PDU{Function: 0x10, Data: make([]byte, MaxPDUSize)}

	got, err := p.AppendBinary(prefix)

	if !errors.Is(err, ErrPDUSize) || !bytes.Equal(got, prefix) {
		t.Errorf("AppendBinary() = % X, %v, want % X, %v", got, err, prefix, ErrPDUSize)
	}
}

func TestPDU_ValidateRequest(t *testing.T) {
	tests := []struct {
		name    string
		pdu     PDU
		wantErr error
	}{
		{name: "function code 1 is a valid request", pdu: PDU{Function: 0x01, Data: []byte{0, 0, 0, 1}}},
		{name: "function code 127 is a valid request", pdu: PDU{Function: 0x7F}},
		{name: "request of 253 bytes is valid", pdu: PDU{Function: 0x10, Data: make([]byte, 252)}},
		{name: "function code 0 is rejected", pdu: PDU{Function: 0x00}, wantErr: ErrFunctionCode},
		{name: "function code 128 is rejected", pdu: PDU{Function: 0x80}, wantErr: ErrFunctionCode},
		{name: "function code 255 is rejected", pdu: PDU{Function: 0xFF}, wantErr: ErrFunctionCode},
		{name: "request of 254 bytes is rejected", pdu: PDU{Function: 0x10, Data: make([]byte, 253)}, wantErr: ErrPDUSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.pdu.ValidateRequest()
			// errors.Is(err, nil) holds only for a nil err.
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ValidateRequest() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFunctionCode_IsException(t *testing.T) {
	for fc := range 256 {
		want := fc >= 0x80
		if got := FunctionCode(fc).IsException(); got != want {
			t.Errorf("FunctionCode(%#02x).IsException() = %v, want %v", fc, got, want)
		}
	}
}

func TestProtocolError(t *testing.T) {
	err := error(&ProtocolError{Kind: ErrPDUSize, Field: "PDU", Detail: "254 bytes, want 1..253", Spec: "APP §4.1"})

	t.Run("message names field, detail and rule", func(t *testing.T) {
		want := "modbus protocol error: PDU: 254 bytes, want 1..253 (APP §4.1)"
		if got := err.Error(); got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})
	t.Run("kind is matched through wrapping", func(t *testing.T) {
		wrapped := errors.Join(errors.New("context"), err)
		if !errors.Is(wrapped, ErrPDUSize) || errors.Is(wrapped, ErrFunctionCode) {
			t.Errorf("errors.Is does not match the kind ErrPDUSize exclusively")
		}
	})
}

func TestProtocolDeviation_String(t *testing.T) {
	d := ProtocolDeviation{Field: "MBAP unit identifier", Detail: "0x01, request 0xFF", Spec: "TCP §3.1.3"}
	want := "MBAP unit identifier: 0x01, request 0xFF (TCP §3.1.3)"
	if got := d.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
