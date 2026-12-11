package values

import (
	"slices"
	"testing"
)

// A device's answer to FC 03, start 52, quantity 10: the response data
// 44 41 30 30 30 30 30 30 31 2d 4e 61 6d 65 00 00 00 00 00 00.
var deviceName = []uint16{0x4441, 0x3030, 0x3030, 0x3030, 0x312D, 0x4E61, 0x6D65, 0x0000, 0x0000, 0x0000}

func TestDecodeText(t *testing.T) {
	tests := []struct {
		name      string
		registers []uint16
		order     ByteOrder
		want      Text
	}{
		{
			name:      "a device name high byte first drops the trailing padding",
			registers: deviceName,
			order:     HighByteFirst,
			want: Text{
				Registers: []string{"DA", "00", "00", "00", "1-", "Na", "me", "··", "··", "··"},
				Combined:  "DA0000001-Name",
			},
		},
		{
			name:      "the same registers low byte first swap each pair",
			registers: deviceName,
			order:     LowByteFirst,
			want: Text{
				Registers: []string{"AD", "00", "00", "00", "-1", "aN", "em", "··", "··", "··"},
				Combined:  "AD000000-1aNem",
			},
		},
		{
			name:      "only null bytes give an empty string",
			registers: []uint16{0x0000, 0x0000},
			order:     HighByteFirst,
			want:      Text{Registers: []string{"··", "··"}, Combined: ""},
		},
		{
			name:      "an odd length ends without the padding byte",
			registers: []uint16{0x3100},
			order:     HighByteFirst,
			want:      Text{Registers: []string{"1·"}, Combined: "1"},
		},
		{
			name:      "a null byte before text is not padding",
			registers: []uint16{0x3100},
			order:     LowByteFirst,
			want:      Text{Registers: []string{"·1"}, Combined: "·1"},
		},
		{
			name:      "a control character shows as the placeholder",
			registers: []uint16{0x4107},
			order:     HighByteFirst,
			want:      Text{Registers: []string{"A·"}, Combined: "A·"},
		},
		{
			name:      "DEL and bytes above 0x7E show as the placeholder",
			registers: []uint16{0x7F80, 0xFFB7},
			order:     HighByteFirst,
			want:      Text{Registers: []string{"··", "··"}, Combined: "····"},
		},
		{
			name:      "spaces and markup characters are printable ASCII and kept",
			registers: []uint16{0x2020, 0x3C62, 0x3E7E},
			order:     HighByteFirst,
			want:      Text{Registers: []string{"  ", "<b", ">~"}, Combined: "  <b>~"},
		},
		{
			name:      "no registers give no text",
			registers: []uint16{},
			order:     HighByteFirst,
			want:      Text{Registers: []string{}, Combined: ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecodeText(tt.registers, tt.order)
			if !slices.Equal(got.Registers, tt.want.Registers) || got.Combined != tt.want.Combined {
				t.Errorf("DecodeText(%04X) = %q / %q, want %q / %q", tt.registers, got.Registers, got.Combined, tt.want.Registers, tt.want.Combined)
			}
		})
	}
}

func TestDecodeText_everyByteIsPrintableASCIIOrThePlaceholder(t *testing.T) {
	for _, order := range []ByteOrder{HighByteFirst, LowByteFirst} {
		for hi := range 256 {
			r := uint16(hi)<<8 | uint16(255-hi)
			got := DecodeText([]uint16{r}, order)
			for _, c := range got.Registers[0] + got.Combined {
				if (c < 0x20 || c > 0x7E) && string(c) != Placeholder {
					t.Fatalf("DecodeText(%04X, %d) = %q / %q, holds %U", r, order, got.Registers[0], got.Combined, c)
				}
			}
		}
	}
}
