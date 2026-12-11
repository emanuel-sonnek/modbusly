package modbus

import (
	"bytes"
	"fmt"
	"testing"
)

// maskOracle computes the result of a mask write bit by bit from the rule
// of APP §6.16, independently of Apply: where And_Mask has a 1, the
// register keeps its current bit; where it has a 0, the bit is taken from
// Or_Mask.
func maskOracle(current, andMask, orMask uint16) uint16 {
	var result uint16
	for bit := range 16 {
		m := uint16(1) << bit
		from := orMask
		if andMask&m != 0 {
			from = current
		}
		if from&m != 0 {
			result |= m
		}
	}
	return result
}

func TestMaskWriteRegisterRequest_Apply_truthTable(t *testing.T) {
	// Result = (Current AND And_Mask) OR (Or_Mask AND (NOT And_Mask)), APP
	// §6.16, evaluated by hand for each combination of the three input
	// bits.
	table := []struct{ current, and, or, result uint16 }{
		{0, 0, 0, 0},
		{0, 0, 1, 1},
		{0, 1, 0, 0},
		{0, 1, 1, 0},
		{1, 0, 0, 0},
		{1, 0, 1, 1},
		{1, 1, 0, 1},
		{1, 1, 1, 1},
	}
	for bit := range 16 {
		for _, row := range table {
			req := MaskWriteRegisterRequest{AndMask: row.and << bit, OrMask: row.or << bit}
			if got, want := req.Apply(row.current<<bit), row.result<<bit; got != want {
				t.Errorf("bit %d, current %d, And_Mask %d, Or_Mask %d: Apply = %#04x, want %#04x",
					bit, row.current, row.and, row.or, got, want)
			}
		}
	}
}

func TestMaskWriteRegisterRequest_Apply_examples(t *testing.T) {
	tests := []struct {
		name             string
		current, and, or uint16
		want             uint16
	}{
		// APP §6.16: 0x12 with And_Mask 0xF2 and Or_Mask 0x25 becomes 0x17.
		{"specification example", 0x0012, 0x00F2, 0x0025, 0x0017},
		// APP §6.16, Note: "If the Or_Mask value is zero, the result is
		// simply the logical ANDing of the current contents and And_Mask."
		{"Or_Mask zero ANDs", 0xA5C3, 0x0FF0, 0x0000, 0x05C0},
		// "If the And_Mask value is zero, the result is equal to the
		// Or_Mask value."
		{"And_Mask zero writes Or_Mask", 0xA5C3, 0x0000, 0x1234, 0x1234},
		{"And_Mask zero, Or_Mask zero clears", 0xFFFF, 0x0000, 0x0000, 0x0000},
		{"And_Mask zero, Or_Mask all ones sets", 0x0000, 0x0000, 0xFFFF, 0xFFFF},
		{"And_Mask all ones keeps the contents, whatever Or_Mask is", 0xA5C3, 0xFFFF, 0x5A3C, 0xA5C3},
		{"And_Mask and Or_Mask all ones keep the contents", 0x0000, 0xFFFF, 0xFFFF, 0x0000},
		{"setting bit 0 only", 0x8000, 0xFFFE, 0x0001, 0x8001},
		{"clearing bit 15 only", 0xFFFF, 0x7FFF, 0x0000, 0x7FFF},
		{"Or_Mask bits under And_Mask ones are ignored", 0x0000, 0xFF00, 0xFFFF, 0x00FF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := MaskWriteRegisterRequest{Address: 4, AndMask: tt.and, OrMask: tt.or}
			if got := req.Apply(tt.current); got != tt.want {
				t.Errorf("Apply(%#04x) = %#04x, want %#04x", tt.current, got, tt.want)
			}
			if got := maskOracle(tt.current, tt.and, tt.or); got != tt.want {
				t.Errorf("test oracle = %#04x, want %#04x", got, tt.want)
			}
		})
	}
}

func TestMaskWriteRegisterRequest_Apply_agreesWithTheOracle(t *testing.T) {
	values := []uint16{0x0000, 0x0001, 0x00FF, 0x0F0F, 0x1234, 0x5AA5, 0x8000, 0xFF00, 0xFFFE, 0xFFFF}
	for _, current := range values {
		for _, and := range values {
			for _, or := range values {
				req := MaskWriteRegisterRequest{AndMask: and, OrMask: or}
				if got, want := req.Apply(current), maskOracle(current, and, or); got != want {
					t.Errorf("current %#04x, And_Mask %#04x, Or_Mask %#04x: Apply = %#04x, oracle %#04x",
						current, and, or, got, want)
				}
			}
		}
	}
}

func TestMaskWriteRegisterRequest_everyAddressAndMaskIsValid(t *testing.T) {
	// APP §6.16: reference address, And_Mask and Or_Mask are each
	// 0x0000 to 0xFFFF; the request has no quantity.
	for _, v := range []uint16{0x0000, 0x0001, 0x00FF, 0x7FFF, 0x8000, 0xFFFE, 0xFFFF} {
		t.Run(fmt.Sprintf("0x%04X", v), func(t *testing.T) {
			req := MaskWriteRegisterRequest{Address: v, AndMask: ^v, OrMask: v}
			if err := req.Validate(); err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
			want := []byte{0x16, byte(v >> 8), byte(v), byte(^v >> 8), byte(^v), byte(v >> 8), byte(v)}
			if got := encoded(t, req); !bytes.Equal(got, want) {
				t.Errorf("request PDU = % X, want % X", got, want)
			}
			if err := req.CheckResponse(response(want...)); err != nil {
				t.Errorf("CheckResponse(echo) = %v, want nil", err)
			}
		})
	}
}

func TestMaskWriteRegisterRequest_functionCode(t *testing.T) {
	// APP §6.16.
	if MaskWriteRegister != 0x16 {
		t.Errorf("MaskWriteRegister = %#02x, want 0x16", MaskWriteRegister)
	}
}
