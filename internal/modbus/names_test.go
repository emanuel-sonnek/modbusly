package modbus

import "testing"

func TestFunctionCode_nameAndSection(t *testing.T) {
	tests := []struct {
		fc            FunctionCode
		name, section string
	}{
		{ReadCoils, "Read Coils", "APP §6.1"},
		{ReadHoldingRegisters, "Read Holding Registers", "APP §6.3"},
		{WriteMultipleRegisters, "Write Multiple Registers", "APP §6.12"},
		{ReadFIFOQueue, "Read FIFO Queue", "APP §6.18"},
		{EncapsulatedInterfaceTransport, "Encapsulated Interface Transport", "APP §6.19"},
		// User-defined, unassigned and exception response codes have no name.
		{0x41, "", ""},
		{0x1F, "", ""},
		{0x83, "", ""},
	}
	for _, tt := range tests {
		if got := tt.fc.Name(); got != tt.name {
			t.Errorf("0x%02X.Name() = %q, want %q", byte(tt.fc), got, tt.name)
		}
		if got := tt.fc.Section(); got != tt.section {
			t.Errorf("0x%02X.Section() = %q, want %q", byte(tt.fc), got, tt.section)
		}
	}
}

func TestFunctionCode_everyPublicCodeHasANameAndSection(t *testing.T) {
	for fc := FunctionCode(1); fc < 0x80; fc++ {
		if ClassifyRequest(PDU{Function: fc, Data: []byte{0x0E, 0, 0}}) != CategoryPublic && fc != Diagnostics {
			continue
		}
		if fc.Name() == "" || fc.Section() == "" {
			t.Errorf("public function code 0x%02X has name %q and section %q", byte(fc), fc.Name(), fc.Section())
		}
	}
}
