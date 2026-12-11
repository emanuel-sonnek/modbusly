package modbus

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// categoryOracle is the category of function codes 1–127 other than 0x08
// and 0x2B, written out from the lists in APP §5, §5.1 and Annex A as
// docs/compliance.md §2–§6 quote them, including the explicit list of
// unassigned codes, so that it is independent of how ClassifyRequest
// builds its table.
func categoryOracle(fc int) FunctionCategory {
	in := func(list ...int) bool { return slices.Contains(list, fc) }
	between := func(lo, hi int) bool { return fc >= lo && fc <= hi }
	switch {
	case in(1, 2, 3, 4, 5, 6, 15, 16, 20, 21, 22, 23, 24):
		return CategoryPublic
	case in(7, 11, 12, 17):
		return CategorySerialLineOnly
	case between(65, 72) || between(100, 110):
		return CategoryUserDefined
	case in(9, 10, 13, 14, 41, 42, 90, 91, 125, 126, 127):
		return CategoryReserved
	case in(18, 19) || between(25, 40) || between(44, 64) || between(73, 89) || between(92, 99) || between(111, 124):
		return CategoryUnassigned
	}
	return CategoryInvalid
}

func TestClassifyRequest_everyFunctionCode(t *testing.T) {
	for fc := range 256 {
		if fc == 0x08 || fc == 0x2B {
			continue
		}
		want := categoryOracle(fc)
		if fc != 0 && fc < 0x80 && want == CategoryInvalid {
			t.Fatalf("oracle has no category for %d", fc)
		}
		for _, data := range [][]byte{nil, {0x00, 0x13}, {0x0E}} {
			if got := ClassifyRequest(PDU{Function: FunctionCode(fc), Data: data}); got != want {
				t.Errorf("ClassifyRequest(%d, % X) = %v, want %v", fc, data, got, want)
			}
		}
	}
}

func TestClassifyRequest_diagnosticsSubFunctions(t *testing.T) {
	// APP §5.1 lists sub-functions 00–18 and 20 of Diagnostics; Annex A
	// reserves 8/19 and 8/21–65535.
	for sub := range 0x10000 {
		want := CategoryReserved
		if sub <= 18 || sub == 20 {
			want = CategorySerialLineOnly
		}
		p := PDU{Function: 0x08, Data: []byte{byte(sub >> 8), byte(sub), 0xA5, 0x37}}
		if got := ClassifyRequest(p); got != want {
			t.Fatalf("ClassifyRequest(0x08 sub-function %d) = %v, want %v", sub, got, want)
		}
	}
	for _, data := range [][]byte{nil, {0x00}} {
		if got := ClassifyRequest(PDU{Function: 0x08, Data: data}); got != CategoryInvalid {
			t.Errorf("ClassifyRequest(0x08 % X) = %v, want invalid without the sub-function", data, got)
		}
	}
}

func TestClassifyRequest_meiTypes(t *testing.T) {
	// APP §6.19, Annex A: MEI types 13 and 14 are assigned, 0–12 and
	// 15–255 reserved.
	for mei := range 256 {
		want := CategoryReserved
		if mei == 13 || mei == 14 {
			want = CategoryPublic
		}
		if got := ClassifyRequest(PDU{Function: 0x2B, Data: []byte{byte(mei), 0x01, 0x00}}); got != want {
			t.Errorf("ClassifyRequest(0x2B / %d) = %v, want %v", mei, got, want)
		}
	}
	if got := ClassifyRequest(PDU{Function: 0x2B}); got != CategoryInvalid {
		t.Errorf("ClassifyRequest(0x2B without MEI type) = %v, want invalid", got)
	}
}

func TestRawRequest_validate(t *testing.T) {
	max := filled(0x41, MaxPDUSize)
	tests := []struct {
		name    string
		req     RawRequest
		wantErr error
	}{
		{"user-defined code without data", RawRequest{PDU: PDU{Function: 0x41}, Category: CategoryUserDefined}, nil},
		{"user-defined code of 253 bytes", RawRequest{PDU: PDU{Function: 0x41, Data: max[1:]}, Category: CategoryUserDefined}, nil},
		{"user-defined code of 254 bytes", RawRequest{PDU: PDU{Function: 0x41, Data: append(slices.Clone(max[1:]), 0)}, Category: CategoryUserDefined}, ErrPDUSize},
		{"serial-line-only Report Server ID", RawRequest{PDU: PDU{Function: 0x11}, Category: CategorySerialLineOnly}, nil},
		{"reserved code 0x5A", RawRequest{PDU: PDU{Function: 0x5A, Data: []byte{1, 2}}, Category: CategoryReserved}, nil},
		{"unassigned code 0x7C", RawRequest{PDU: PDU{Function: 0x7C}, Category: CategoryUnassigned}, nil},
		{"public code 0x03", RawRequest{PDU: PDU{Function: 0x03, Data: []byte{0, 0, 0, 1}}, Category: CategoryPublic}, nil},
		{"CANopen General Reference", RawRequest{PDU: PDU{Function: 0x2B, Data: []byte{0x0D, 0x00}}, Category: CategoryPublic}, nil},
		{"reserved MEI type", RawRequest{PDU: PDU{Function: 0x2B, Data: []byte{0x0F}}, Category: CategoryReserved}, nil},
		{"reserved Diagnostics sub-function 19", RawRequest{PDU: PDU{Function: 0x08, Data: []byte{0x00, 0x13}}, Category: CategoryReserved}, nil},
		{"Diagnostics Return Query Data", RawRequest{PDU: PDU{Function: 0x08, Data: []byte{0x00, 0x00, 0xA5, 0x37}}, Category: CategorySerialLineOnly}, nil},
		{"reserved code confirmed as user-defined", RawRequest{PDU: PDU{Function: 0x5A}, Category: CategoryUserDefined}, ErrCategory},
		{"serial-line-only code confirmed as public", RawRequest{PDU: PDU{Function: 0x07}, Category: CategoryPublic}, ErrCategory},
		{"reserved sub-function confirmed as serial line only", RawRequest{PDU: PDU{Function: 0x08, Data: []byte{0x00, 0x15}}, Category: CategorySerialLineOnly}, ErrCategory},
		{"reserved MEI type confirmed as public", RawRequest{PDU: PDU{Function: 0x2B, Data: []byte{0x00}}, Category: CategoryPublic}, ErrCategory},
		{"no category confirmed", RawRequest{PDU: PDU{Function: 0x41}}, ErrCategory},
		{"function code 0", RawRequest{PDU: PDU{Function: 0x00}, Category: CategoryInvalid}, ErrFunctionCode},
		{"exception function code", RawRequest{PDU: PDU{Function: 0x81, Data: []byte{0x01}}, Category: CategoryInvalid}, ErrFunctionCode},
		{"Diagnostics without its sub-function", RawRequest{PDU: PDU{Function: 0x08, Data: []byte{0x00}}, Category: CategorySerialLineOnly}, ErrPDUSize},
		{"0x2B without its MEI type", RawRequest{PDU: PDU{Function: 0x2B}, Category: CategoryPublic}, ErrPDUSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.Validate()
			p, encErr := tt.req.Encode()

			if !errors.Is(err, tt.wantErr) || (err == nil) != (tt.wantErr == nil) || !errors.Is(encErr, tt.wantErr) {
				t.Fatalf("Validate() = %v, Encode() error = %v; want %v", err, encErr, tt.wantErr)
			}
			var pe *ProtocolError
			if errors.As(err, &pe) {
				t.Errorf("request error is a *ProtocolError: %v", err)
			}
			if err != nil {
				if cerr := tt.req.CheckResponse(PDU{Function: tt.req.PDU.Function}); !errors.Is(cerr, tt.wantErr) {
					t.Errorf("CheckResponse() error = %v, want Validate's", cerr)
				}
				return
			}
			if got := marshalled(t, p, encErr); !bytes.Equal(got[1:], tt.req.PDU.Data) || got[0] != byte(tt.req.PDU.Function) {
				t.Errorf("Encode() = % X, want the request unchanged", got)
			}
		})
	}
}

func TestRawRequest_encodeCopiesTheData(t *testing.T) {
	data := []byte{0x01, 0x02, 0x03}
	req := RawRequest{PDU: PDU{Function: 0x64, Data: data}, Category: CategoryUserDefined}
	p, err := req.Encode()
	if err != nil {
		t.Fatal(err)
	}
	data[0] = 0xFF
	if p.Data[0] != 0x01 {
		t.Error("the encoded request shares memory with the caller's data")
	}
}

func TestRawRequest_checkResponse(t *testing.T) {
	user := RawRequest{PDU: PDU{Function: 0x41, Data: []byte{0x00, 0x01}}, Category: CategoryUserDefined}
	canopen := RawRequest{PDU: PDU{Function: 0x2B, Data: []byte{0x0D, 0x00, 0x01}}, Category: CategoryPublic}
	tests := []struct {
		name    string
		req     RawRequest
		resp    PDU
		wantErr error
	}{
		{"any normal response to a user-defined code", user, response(0x41, 0xDE, 0xAD), nil},
		{"a normal response without data", user, response(0x41), nil},
		{"answered with another function code", user, response(0x42, 0x00), ErrFunctionCode},
		{"CANopen response repeating the MEI type", canopen, response(0x2B, 0x0D, 0x12, 0x34), nil},
		{"CANopen response with only the MEI type", canopen, response(0x2B, 0x0D), nil},
		{"CANopen response with MEI type 0x0E", canopen, response(0x2B, 0x0E, 0x01), ErrEcho},
		{"CANopen response without MEI type", canopen, response(0x2B), ErrTruncated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.CheckResponse(tt.resp)
			if !errors.Is(err, tt.wantErr) || (err == nil) != (tt.wantErr == nil) {
				t.Fatalf("CheckResponse() = %v, want %v", err, tt.wantErr)
			}
			var pe *ProtocolError
			if err != nil && !errors.As(err, &pe) {
				t.Errorf("error %v is not a *ProtocolError", err)
			}
		})
	}
	for _, req := range []RawRequest{user, canopen} {
		for code := range 256 {
			err := req.CheckResponse(PDU{Function: req.PDU.Function | 0x80, Data: []byte{byte(code)}})
			var ee *ExceptionError
			if !errors.As(err, &ee) || *ee != (ExceptionError{Function: req.PDU.Function, Code: ExceptionCode(code)}) {
				t.Errorf("0x%02X exception %#02x: %v, want *ExceptionError", byte(req.PDU.Function), code, err)
			}
		}
	}
}

func TestFunctionCategory_String(t *testing.T) {
	want := map[FunctionCategory]string{
		CategoryInvalid: "invalid", CategoryPublic: "public", CategorySerialLineOnly: "serial line only",
		CategoryUserDefined: "user-defined", CategoryReserved: "reserved", CategoryUnassigned: "unassigned",
		FunctionCategory(99): "FunctionCategory(99)",
	}
	for c, s := range want {
		if c.String() != s {
			t.Errorf("String() = %q, want %q", c.String(), s)
		}
	}
}
