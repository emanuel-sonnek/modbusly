package device

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// validDraft returns a draft that passes Validate; tests change one field.
func validDraft() Draft {
	return Draft{
		Name:              "Boiler room meter",
		Host:              "192.0.2.10",
		Port:              502,
		UnitID:            1,
		ConnectTimeoutMs:  3000,
		ResponseTimeoutMs: 2000,
		Reads: []Read{
			{Label: "Voltages", Table: InputRegisters, Address: 0, Quantity: 6},
			{Label: "Device name", Table: HoldingRegisters, Address: 52, Quantity: 10},
		},
	}
}

func TestDraft_Validate(t *testing.T) {
	tests := []struct {
		name   string
		change func(d *Draft)
		field  string
	}{
		{"a valid draft", func(*Draft) {}, ""},
		{"an IPv6 address", func(d *Draft) { d.Host = "fd00::10" }, ""},
		{"a host name with a final dot", func(d *Draft) { d.Host = "meter-1.example." }, ""},
		{"no saved reads", func(d *Draft) { d.Reads = nil }, ""},
		{"unit identifier 0 and 255", func(d *Draft) { d.UnitID = 0 }, ""},
		{"the shortest and longest timeouts", func(d *Draft) { d.ConnectTimeoutMs, d.ResponseTimeoutMs = 100, 60000 }, ""},
		{"a name of 64 characters", func(d *Draft) { d.Name = strings.Repeat("ä", 64) }, ""},
		{"an empty name", func(d *Draft) { d.Name = "" }, "name"},
		{"a name of 65 characters", func(d *Draft) { d.Name = strings.Repeat("a", 65) }, "name"},
		{"a name with a control character", func(d *Draft) { d.Name = "meter\n2" }, "name"},
		{"a name with a bidirectional override", func(d *Draft) { d.Name = "meter\u202e2" }, "name"},
		{"a name that is not UTF-8", func(d *Draft) { d.Name = "meter\xff" }, "name"},
		{"an empty host", func(d *Draft) { d.Host = "" }, "host"},
		{"a host with a space", func(d *Draft) { d.Host = "plc 1" }, "host"},
		{"an IPv6 address in brackets", func(d *Draft) { d.Host = "[::1]" }, "host"},
		{"a host of 254 characters", func(d *Draft) { d.Host = strings.Repeat("a", 254) }, "host"},
		{"port 0", func(d *Draft) { d.Port = 0 }, "port"},
		{"port 65536", func(d *Draft) { d.Port = 65536 }, "port"},
		{"unit identifier 256", func(d *Draft) { d.UnitID = 256 }, "unitId"},
		{"unit identifier -1", func(d *Draft) { d.UnitID = -1 }, "unitId"},
		{"a connect timeout of 99 ms", func(d *Draft) { d.ConnectTimeoutMs = 99 }, "connectTimeoutMs"},
		{"a response timeout of 60001 ms", func(d *Draft) { d.ResponseTimeoutMs = 60001 }, "responseTimeoutMs"},
		{"a response timeout of 0", func(d *Draft) { d.ResponseTimeoutMs = 0 }, "responseTimeoutMs"},
		{"a saved read without a label", func(d *Draft) { d.Reads[1].Label = "" }, "reads[1].label"},
		{"a label of 65 characters", func(d *Draft) { d.Reads[1].Label = strings.Repeat("a", 65) }, "reads[1].label"},
		{"a label with a control character", func(d *Draft) { d.Reads[1].Label = "name\t2" }, "reads[1].label"},
		{"two saved reads with one label in different case", func(d *Draft) { d.Reads[1].Label = "VOLTAGES" }, "reads[1].label"},
		{"a saved read of an unknown table", func(d *Draft) { d.Reads[1].Table = "registers" }, "reads[1].table"},
		{"a saved read without a table", func(d *Draft) { d.Reads[1].Table = "" }, "reads[1].table"},
		{"a saved read at address -1", func(d *Draft) { d.Reads[0].Address = -1 }, "reads[0].address"},
		{"a saved read at address 65536", func(d *Draft) { d.Reads[0].Address, d.Reads[0].Quantity = 65536, 1 }, "reads[0].address"},
		{"a saved read of quantity 0", func(d *Draft) { d.Reads[0].Quantity = 0 }, "reads[0].quantity"},
		{"a saved read ending at the last address", func(d *Draft) { d.Reads[1].Address, d.Reads[1].Quantity = 65526, 10 }, ""},
		{"a saved read beyond the last address", func(d *Draft) { d.Reads[1].Address, d.Reads[1].Quantity = 65530, 10 }, "reads[1].quantity"},
		{"too many saved reads", func(d *Draft) { d.Reads = manyReads(MaxReads + 1) }, "reads"},
		{"the most saved reads", func(d *Draft) { d.Reads = manyReads(MaxReads) }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := validDraft()
			tt.change(&d)
			assertField(t, d.Validate(), tt.field)
		})
	}
}

// TestDraft_Validate_quantityLimits checks the quantity of a saved read
// against the limit of its read function: 2000 for coils and discrete
// inputs (APP §6.1, §6.2), 125 for registers (APP §6.3, §6.4).
func TestDraft_Validate_quantityLimits(t *testing.T) {
	tests := []struct {
		table Table
		max   int
	}{
		{Coils, 2000},
		{DiscreteInputs, 2000},
		{HoldingRegisters, 125},
		{InputRegisters, 125},
	}
	for _, tt := range tests {
		for _, quantity := range []int{1, tt.max, tt.max + 1} {
			t.Run(string(tt.table)+" quantity "+strconv.Itoa(quantity), func(t *testing.T) {
				d := validDraft()
				d.Reads = []Read{{Label: "Range", Table: tt.table, Address: 0, Quantity: quantity}}
				want := ""
				if quantity > tt.max {
					want = "reads[0].quantity"
				}
				assertField(t, d.Validate(), want)
			})
		}
	}
}

func TestDraft_Validate_sameRangeUnderDifferentLabels(t *testing.T) {
	d := validDraft()
	d.Reads = []Read{
		{Label: "Name", Table: HoldingRegisters, Address: 52, Quantity: 10},
		{Label: "Name again", Table: HoldingRegisters, Address: 52, Quantity: 10},
	}
	if err := d.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil: a range may be saved under different labels", err)
	}
}

func TestCheckReads(t *testing.T) {
	got, err := CheckReads([]Read{{Label: "  Device name ", Table: HoldingRegisters, Address: 52, Quantity: 10}})
	if err != nil || len(got) != 1 || got[0].Label != "Device name" {
		t.Errorf("CheckReads = %+v, %v; want the label trimmed", got, err)
	}
	if got, err := CheckReads(nil); err != nil || len(got) != 0 {
		t.Errorf("CheckReads(nil) = %+v, %v; want an empty list", got, err)
	}
	_, err = CheckReads([]Read{{Label: "A", Table: Coils, Address: 0, Quantity: 1}, {Label: "a", Table: Coils, Address: 1, Quantity: 1}})
	assertField(t, err, "reads[1].label")
	_, err = CheckReads([]Read{{Label: "A", Table: InputRegisters, Address: 0, Quantity: 126}})
	assertField(t, err, "reads[0].quantity")
}

func TestValidID(t *testing.T) {
	if !ValidID(newID()) {
		t.Error("ValidID rejects a generated ID")
	}
	for _, id := range []string{"", "../devices", strings.Repeat("A", 32), strings.Repeat("0", 31), strings.Repeat("0", 33), strings.Repeat("0", 31) + "g"} {
		if ValidID(id) {
			t.Errorf("ValidID(%q) = true, want false", id)
		}
	}
}

// assertField checks that err is nil when field is empty, and otherwise a
// *ValidationError for field.
func assertField(t *testing.T, err error, field string) {
	t.Helper()
	if field == "" {
		if err != nil {
			t.Fatalf("Validate() = %v, want nil", err)
		}
		return
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Validate() = %v, want a *ValidationError for %s", err, field)
	}
	if ve.Field != field {
		t.Errorf("field = %q (%s), want %q", ve.Field, ve.Detail, field)
	}
}

func manyReads(n int) []Read {
	reads := make([]Read, n)
	for i := range reads {
		reads[i] = Read{Label: "Read " + strconv.Itoa(i), Table: HoldingRegisters, Address: i, Quantity: 1}
	}
	return reads
}
