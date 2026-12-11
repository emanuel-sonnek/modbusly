package inspect

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

// adu builds an ADU from hexadecimal text; spaces are ignored.
func adu(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// checkCoverage asserts the package's invariant: the fields cover the
// frame from its first to its last byte, in order, without gaps or
// overlaps, and none is empty.
func checkCoverage(t testing.TB, frame []byte, fields []Field) {
	t.Helper()
	at := 0
	for i, f := range fields {
		if f.Offset != at || f.Length <= 0 {
			t.Fatalf("field %d %q at %d+%d, want offset %d and a positive length", i, f.Name, f.Offset, f.Length, at)
		}
		if f.Name == "" || f.Value == "" {
			t.Fatalf("field %d at %d has name %q and value %q, want both", i, f.Offset, f.Name, f.Value)
		}
		at += f.Length
	}
	if at != len(frame) {
		t.Fatalf("fields cover %d of %d bytes", at, len(frame))
	}
}

// want is the expected part of a field.
type want struct {
	name, value, spec string
	problem           bool
}

func checkFields(t *testing.T, frame []byte, got []Field, wants []want) {
	t.Helper()
	checkCoverage(t, frame, got)
	if len(got) != len(wants) {
		for _, f := range got {
			t.Logf("%d+%d %s = %s (%s) %s", f.Offset, f.Length, f.Name, f.Value, f.Spec, f.Problem)
		}
		t.Fatalf("got %d fields, want %d", len(got), len(wants))
	}
	for i, w := range wants {
		f := got[i]
		if f.Name != w.name || f.Value != w.value || (w.spec != "" && f.Spec != w.spec) || (f.Problem != "") != w.problem {
			t.Errorf("field %d = {%q %q %q problem %q}, want {%q %q %q problem %v}", i, f.Name, f.Value, f.Spec, f.Problem, w.name, w.value, w.spec, w.problem)
		}
	}
}

// mbap is the MBAP header of the examples: transaction 0x0001, unit 0xFF.
func mbap(length string) []want {
	return []want{
		{"Transaction identifier", "0x0001", "TCP §3.1.3", false},
		{"Protocol identifier", "0 (Modbus)", "TCP §3.1.3", false},
		{"Length", length + " bytes follow (unit identifier and PDU)", "TCP §3.1.3", false},
		{"Unit identifier", "255 (0xFF)", "TCP §3.1.3", false},
	}
}

func TestRequest_specificationExamples(t *testing.T) {
	tests := []struct {
		name  string
		frame string
		want  []want
	}{
		{"read holding registers, APP §6.3 example", "0001 0000 0006 ff 03 006b 0003", append(mbap("6"),
			want{"Function code", "0x03: Read Holding Registers", "APP §6.3", false},
			want{"Starting address", "107 (0x006B)", "APP §6.3", false},
			want{"Quantity of registers", "3", "APP §6.3", false},
		)},
		{"read coils, APP §6.1 example", "0001 0000 0006 ff 01 0013 0013", append(mbap("6"),
			want{"Function code", "0x01: Read Coils", "APP §6.1", false},
			want{"Starting address", "19 (0x0013)", "APP §6.1", false},
			want{"Quantity of coils", "19", "APP §6.1", false},
		)},
		{"write single coil, APP §6.5 example", "0001 0000 0006 ff 05 00ac ff00", append(mbap("6"),
			want{"Function code", "0x05: Write Single Coil", "APP §6.5", false},
			want{"Output address", "172 (0x00AC)", "APP §6.5", false},
			want{"Output value", "0xFF00 (ON)", "APP §6.5", false},
		)},
		{"write single register, APP §6.6 example", "0001 0000 0006 ff 06 0001 0003", append(mbap("6"),
			want{"Function code", "0x06: Write Single Register", "APP §6.6", false},
			want{"Register address", "1 (0x0001)", "APP §6.6", false},
			want{"Register value", "3 (0x0003)", "APP §6.6", false},
		)},
		{"write multiple coils, APP §6.11 example", "0001 0000 0009 ff 0f 0013 000a 02 cd 01", append(mbap("9"),
			want{"Function code", "0x0F: Write Multiple Coils", "APP §6.11", false},
			want{"Starting address", "19 (0x0013)", "APP §6.11", false},
			want{"Quantity of outputs", "10", "APP §6.11", false},
			want{"Byte count", "2 bytes follow", "APP §6.11", false},
			want{"Outputs at addresses 19–26", "0xCD: ON OFF ON ON OFF OFF ON ON", "APP §6.11", false},
			want{"Outputs at addresses 27–28", "0x01: ON OFF", "APP §6.11", false},
		)},
		{"write multiple registers, APP §6.12 example", "0001 0000 000b ff 10 0001 0002 04 000a 0102", append(mbap("11"),
			want{"Function code", "0x10: Write Multiple Registers", "APP §6.12", false},
			want{"Starting address", "1 (0x0001)", "APP §6.12", false},
			want{"Quantity of registers", "2", "APP §6.12", false},
			want{"Byte count", "4 bytes follow", "APP §6.12", false},
			want{"Register at address 1", "10 (0x000A)", "APP §6.12", false},
			want{"Register at address 2", "258 (0x0102)", "APP §6.12", false},
		)},
		{"read device identification, APP §6.21", "0001 0000 0005 ff 2b 0e 01 00", append(mbap("5"),
			want{"Function code", "0x2B: Encapsulated Interface Transport", "APP §6.19", false},
			want{"MEI type", "0x0E: Read Device Identification", "APP §6.19", false},
			want{"Read Device ID code", "0x01: basic (stream access)", "APP §6.21", false},
			want{"Object ID", "0x00: VendorName", "APP §6.21", false},
		)},
		{"user-defined function code, data not interpreted", "0001 0000 0004 ff 41 0102", append(mbap("4"),
			want{"Function code", "0x41 (user-defined)", "APP §4.1", false},
			want{"Data", "2 bytes, not interpreted: 01 02", "", false},
		)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := adu(t, tt.frame)
			checkFields(t, frame, Request(frame), tt.want)
		})
	}
}

func TestResponse_specificationExamples(t *testing.T) {
	tests := []struct {
		name, request, response string
		want                    []want
	}{
		{"read holding registers, APP §6.3 example", "0001 0000 0006 ff 03 006b 0003", "0001 0000 0009 ff 03 06 022b 0000 0064", append(mbap("9"),
			want{"Function code", "0x03: Read Holding Registers", "APP §6.3", false},
			want{"Byte count", "6 bytes follow (2 × 3 registers = 6)", "APP §6.3", false},
			want{"Register at address 107", "555 (0x022B)", "APP §6.3", false},
			want{"Register at address 108", "0 (0x0000)", "APP §6.3", false},
			want{"Register at address 109", "100 (0x0064)", "APP §6.3", false},
		)},
		{"read coils, APP §6.1 example", "0001 0000 0006 ff 01 0013 0013", "0001 0000 0006 ff 01 03 cd 6b 05", append(mbap("6"),
			want{"Function code", "0x01: Read Coils", "APP §6.1", false},
			want{"Byte count", "3 bytes follow (⌈19 coils / 8⌉ = 3)", "APP §6.1", false},
			want{"Coil status at addresses 19–26", "0xCD: ON OFF ON ON OFF OFF ON ON", "APP §6.1", false},
			want{"Coil status at addresses 27–34", "0x6B: ON ON OFF ON OFF ON ON OFF", "APP §6.1", false},
			want{"Coil status at addresses 35–37", "0x05: ON OFF ON", "APP §6.1", false},
		)},
		{"write single coil echo, APP §6.5 example", "0001 0000 0006 ff 05 00ac ff00", "0001 0000 0006 ff 05 00ac ff00", append(mbap("6"),
			want{"Function code", "0x05: Write Single Coil", "APP §6.5", false},
			want{"Output address", "172 (0x00AC)", "APP §6.5", false},
			want{"Output value", "0xFF00 (ON)", "APP §6.5", false},
		)},
		{"write multiple registers, APP §6.12 example", "0001 0000 000b ff 10 0001 0002 04 000a 0102", "0001 0000 0006 ff 10 0001 0002", append(mbap("6"),
			want{"Function code", "0x10: Write Multiple Registers", "APP §6.12", false},
			want{"Starting address", "1 (0x0001)", "APP §6.12", false},
			want{"Quantity of registers", "2", "APP §6.12", false},
		)},
		{"exception response, APP §7 example", "0001 0000 0006 ff 01 04a1 0001", "0001 0000 0003 ff 81 02", append(mbap("3"),
			want{"Function code", "0x81: exception response to 0x01: Read Coils", "APP §7", false},
			want{"Exception code", "0x02: Illegal Data Address", "APP §7", false},
		)},
		{"read device identification, APP §6.21", "0001 0000 0005 ff 2b 0e 01 00",
			"0001 0000 001b ff 2b 0e 01 81 00 00 02 00 04 4163 6d65 01 0b 50726f647563742058 5858",
			append(mbap("27"),
				want{"Function code", "0x2B: Encapsulated Interface Transport", "APP §6.19", false},
				want{"MEI type", "0x0E: Read Device Identification", "APP §6.19", false},
				want{"Read Device ID code", "0x01: basic (stream access)", "APP §6.21", false},
				want{"Conformity level", "basic identification, stream and individual access (0x81)", "APP §6.21", false},
				want{"More Follows", "0x00: no more objects", "APP §6.21", false},
				want{"Next object ID", "0x00: VendorName", "APP §6.21", false},
				want{"Number of objects", "2", "APP §6.21", false},
				want{"Object 1: ID", "0x00: VendorName", "APP §6.21", false},
				want{"Object 1: length", "4 bytes", "APP §6.21", false},
				want{"Object 1: VendorName", `"Acme"`, "APP §6.21", false},
				want{"Object 2: ID", "0x01: ProductCode", "APP §6.21", false},
				want{"Object 2: length", "11 bytes", "APP §6.21", false},
				want{"Object 2: ProductCode", `"Product XXX"`, "APP §6.21", false},
			)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := adu(t, tt.response)
			checkFields(t, frame, Response(frame, adu(t, tt.request)), tt.want)
		})
	}
}

func TestResponse_marksWhatBreaksTheRules(t *testing.T) {
	readHR := "0001 0000 0006 ff 03 006b 0003"
	tests := []struct {
		name, request, response string
		// fields are the names of the fields that have a problem.
		fields []string
	}{
		{"transaction identifier of another request", readHR, "0002 0000 0009 ff 03 06 022b 0000 0064", []string{"Transaction identifier"}},
		{"protocol identifier not 0", readHR, "0001 0001 0009 ff 03 06 022b 0000 0064", []string{"Protocol identifier"}},
		{"length announcing more bytes than follow", readHR, "0001 0000 000a ff 03 06 022b 0000 0064", []string{"Length"}},
		{"unit identifier not copied", readHR, "0001 0000 0009 01 03 06 022b 0000 0064", []string{"Unit identifier"}},
		{"function code that does not answer the request", readHR, "0001 0000 0009 ff 04 06 022b 0000 0064", []string{"Function code"}},
		{"byte count for another quantity", readHR, "0001 0000 0007 ff 03 04 022b 0000", []string{"Byte count"}},
		{"register value cut short", readHR, "0001 0000 0008 ff 03 06 022b 0000 00", []string{"Byte count", "Register at address 109"}},
		{"bytes after the last register", readHR, "0001 0000 000b ff 03 06 022b 0000 0064 0000", []string{"Unexpected data"}},
		{"non-zero padding bits", "0001 0000 0006 ff 01 0013 0013", "0001 0000 0006 ff 01 03 cd 6b 0d", []string{"Coil status at addresses 35–37"}},
		{"echo of another value", "0001 0000 0006 ff 06 0001 0003", "0001 0000 0006 ff 06 0001 0004", []string{"Register value"}},
		{"echo of another quantity", "0001 0000 000b ff 10 0001 0002 04 000a 0102", "0001 0000 0006 ff 10 0001 0003", []string{"Quantity of registers"}},
		{"undefined conformity level", "0001 0000 0005 ff 2b 0e 01 00", "0001 0000 0008 ff 2b 0e 01 04 00 00 00", []string{"Conformity level"}},
		{"more follows not 0x00 or 0xFF", "0001 0000 0005 ff 2b 0e 01 00", "0001 0000 0008 ff 2b 0e 01 01 01 00 00", []string{"More Follows"}},
		{"object value cut short", "0001 0000 0005 ff 2b 0e 01 00", "0001 0000 000b ff 2b 0e 01 01 00 00 01 00 04 41", []string{"Object 1: VendorName"}},
		{"exception response with two codes", readHR, "0001 0000 0004 ff 83 02 02", []string{"Unexpected data"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := adu(t, tt.response)
			fields := Response(frame, adu(t, tt.request))
			checkCoverage(t, frame, fields)
			var marked []string
			for _, f := range fields {
				if f.Problem != "" {
					marked = append(marked, f.Name)
				}
			}
			if !slices.Equal(marked, tt.fields) {
				t.Errorf("fields with a problem: %q, want %q", marked, tt.fields)
			}
		})
	}
}

func TestRequest_marksInvalidFields(t *testing.T) {
	tests := []struct {
		name, request, field string
	}{
		{"quantity 0", "0001 0000 0006 ff 03 0000 0000", "Quantity of registers"},
		{"126 registers", "0001 0000 0006 ff 03 0000 007e", "Quantity of registers"},
		{"2001 coils", "0001 0000 0006 ff 01 0000 07d1", "Quantity of coils"},
		{"range beyond address 65535", "0001 0000 0006 ff 03 ffff 0002", "Quantity of registers"},
		{"coil value other than ON or OFF", "0001 0000 0006 ff 05 0000 0001", "Output value"},
		{"byte count for another quantity", "0001 0000 0009 ff 0f 0013 000a 01 cd 01", "Byte count"},
		{"function code 0", "0001 0000 0002 ff 00", "Function code"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := adu(t, tt.request)
			fields := Request(frame)
			checkCoverage(t, frame, fields)
			var marked []string
			for _, f := range fields {
				if f.Problem != "" {
					marked = append(marked, f.Name)
				}
			}
			if len(marked) == 0 || marked[0] != tt.field {
				t.Errorf("fields with a problem: %q, want %q first", marked, tt.field)
			}
		})
	}
}

func TestResponse_withoutRequestAnnotatesTheFrameAlone(t *testing.T) {
	frame := adu(t, "0001 0000 0005 ff 01 02 cd 01")
	fields := Response(frame, nil)
	checkCoverage(t, frame, fields)
	for _, f := range fields {
		if f.Problem != "" {
			t.Errorf("field %q has problem %q without a request to compare with", f.Name, f.Problem)
		}
	}
	if got := fields[len(fields)-1].Name; got != "Coil status at addresses 8–15" {
		t.Errorf("last field %q, want every bit of the byte count shown", got)
	}
}

func TestAnnotation_truncatedFrames(t *testing.T) {
	full := adu(t, "0001 0000 0009 ff 03 06 022b 0000 0064")
	req := adu(t, "0001 0000 0006 ff 03 006b 0003")
	for n := 0; n <= len(full); n++ {
		frame := full[:n]
		fields := Response(frame, req)
		checkCoverage(t, frame, fields)
		if n > 0 && n < len(full) && !slices.ContainsFunc(fields, func(f Field) bool { return f.Problem != "" }) {
			t.Errorf("%d of %d bytes: no field is marked", n, len(full))
		}
		checkCoverage(t, frame, Request(frame))
	}
}

func FuzzAnnotate(f *testing.F) {
	f.Add(adu(f, "0001 0000 0009 ff 03 06 022b 0000 0064"), adu(f, "0001 0000 0006 ff 03 006b 0003"))
	f.Add(adu(f, "0001 0000 0006 ff 01 03 cd 6b 05"), adu(f, "0001 0000 0006 ff 01 0013 0013"))
	f.Add(adu(f, "0001 0000 001b ff 2b 0e 01 81 00 00 02 00 04 4163 6d65 01 0b 50726f647563742058 5858"), adu(f, "0001 0000 0005 ff 2b 0e 01 00"))
	f.Add(adu(f, "0001 0000 0003 ff 81 02"), adu(f, "0001 0000 000b ff 10 0001 0002 04 000a 0102"))
	f.Add([]byte{}, []byte{0, 0, 0, 0, 0, 2, 0xff, 0x0f})
	f.Fuzz(func(t *testing.T, response, request []byte) {
		checkCoverage(t, response, Response(response, request))
		checkCoverage(t, request, Request(request))
	})
}
