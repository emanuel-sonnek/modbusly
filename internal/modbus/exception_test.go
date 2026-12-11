package modbus

import (
	"errors"
	"strings"
	"testing"
)

// app7Names is the exception code table of APP §7, written out
// independently of the implementation.
var app7Names = map[byte]string{
	0x01: "Illegal Function",
	0x02: "Illegal Data Address",
	0x03: "Illegal Data Value",
	0x04: "Server Device Failure",
	0x05: "Acknowledge",
	0x06: "Server Device Busy",
	0x08: "Memory Parity Error",
	0x0A: "Gateway Path Unavailable",
	0x0B: "Gateway Target Device Failed to Respond",
}

func TestExceptionCode_namesOfAPP7(t *testing.T) {
	for code := range 256 {
		c := ExceptionCode(code)
		want, defined := app7Names[byte(code)]
		if !defined {
			want = "unknown exception code"
		}
		if got := c.String(); got != want {
			t.Errorf("ExceptionCode(%#02x).String() = %q, want %q", code, got, want)
		}
		if got := c.Defined(); got != defined {
			t.Errorf("ExceptionCode(%#02x).Defined() = %v, want %v", code, got, defined)
		}
	}
}

func TestReadRequest_decodesEveryExceptionCode(t *testing.T) {
	for _, f := range readFunctions {
		req := ReadRequest{Function: f.fc, Quantity: 1}
		for code := range 256 {
			resp := PDU{Function: f.fc | 0x80, Data: []byte{byte(code)}}
			var err error
			if f.bits {
				_, _, err = req.ParseBits(resp)
			} else {
				_, err = req.ParseRegisters(resp)
			}
			var ee *ExceptionError
			if !errors.As(err, &ee) || ee.Function != f.fc || ee.Code != ExceptionCode(code) {
				t.Errorf("function %#02x, exception code %#02x: error = %v, want *ExceptionError with that code", f.fc, code, err)
			}
		}
	}
}

func TestExceptionError_Error(t *testing.T) {
	tests := []struct {
		name string
		err  *ExceptionError
		want string
	}{
		{
			name: "defined code is named",
			err:  &ExceptionError{Function: ReadHoldingRegisters, Code: IllegalDataAddress},
			want: "modbus exception 0x02 (Illegal Data Address) for function code 0x03",
		},
		{
			name: "undefined code is called unknown",
			err:  &ExceptionError{Function: ReadCoils, Code: 0x07},
			want: "modbus exception 0x07 (unknown exception code) for function code 0x01",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExceptionError_isNotAProtocolError(t *testing.T) {
	err := error(&ExceptionError{Function: ReadCoils, Code: IllegalFunction})
	var pe *ProtocolError
	if errors.As(err, &pe) || strings.Contains(err.Error(), "protocol error") {
		t.Errorf("an exception response is a valid response, but %v reads as a protocol error", err)
	}
}
