// Package values interprets register values for display. Modbus defines
// only bits and 16-bit registers (APP §4.2, §4.3); every interpretation
// here is a device convention outside the specification, shown next to the
// raw values, never instead of them.
package values

import (
	"bytes"
	"strings"
)

// ByteOrder is the order in which the two bytes of a register become characters.
type ByteOrder int

const (
	// HighByteFirst reads the high byte first, the order in which a
	// register is sent (APP §4.2: big-endian): 0x4441 is "DA".
	HighByteFirst ByteOrder = iota
	// LowByteFirst reads the low byte first, as some devices store text: 0x4441 is "AD".
	LowByteFirst
)

// Placeholder stands for every byte that is not printable ASCII
// (0x20–0x7E), 0x00 included, so that no control character, byte above
// 0x7E or invalid UTF-8 reaches the display.
const Placeholder = "·"

// Text is a range of registers read as ASCII text, two characters per register.
type Text struct {
	// Registers holds the two characters of each register, in register order.
	Registers []string
	// Combined is the text of the whole range without its trailing 0x00
	// padding; a 0x00 before other bytes shows as Placeholder.
	Combined string
}

// DecodeText reads registers as ASCII text in the given byte order.
func DecodeText(registers []uint16, order ByteOrder) Text {
	raw := make([]byte, 0, 2*len(registers))
	for _, r := range registers {
		hi, lo := byte(r>>8), byte(r)
		if order == LowByteFirst {
			hi, lo = lo, hi
		}
		raw = append(raw, hi, lo)
	}
	t := Text{Registers: make([]string, len(registers))}
	for i := range registers {
		t.Registers[i] = printable(raw[2*i : 2*i+2])
	}
	t.Combined = printable(bytes.TrimRight(raw, "\x00"))
	return t
}

func printable(b []byte) string {
	var s strings.Builder
	for _, c := range b {
		if c < 0x20 || c > 0x7E {
			s.WriteString(Placeholder)
			continue
		}
		s.WriteByte(c)
	}
	return s.String()
}
