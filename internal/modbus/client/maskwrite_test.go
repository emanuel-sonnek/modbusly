package client

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

func TestMaskWriteRegister_readBackFromDeterministicServer(t *testing.T) {
	// The server computes the result bit by bit on its own; the test
	// expects what modbus.MaskWriteRegisterRequest.Apply previews, so that
	// two implementations of APP §6.16 are compared.
	masks := []struct {
		name     string
		and, or  uint16
		changing bool // false: the mask leaves every register unchanged
	}{
		{"specification masks 0x00F2 and 0x0025", 0x00F2, 0x0025, true},
		{"And_Mask 0x0000 writes Or_Mask", 0x0000, 0x5AA5, true},
		{"And_Mask 0x0000 and Or_Mask 0x0000 clear", 0x0000, 0x0000, true},
		{"Or_Mask 0x0000 clears the bits outside And_Mask", 0x0FF0, 0x0000, true},
		{"setting the low byte", 0xFF00, 0x00FF, true},
		{"toggling nothing: And_Mask 0xFFFF", 0xFFFF, 0x1234, false},
	}
	for _, mk := range masks {
		for _, address := range []uint16{0, 4, 1000, 0xFFFF} {
			t.Run(fmt.Sprintf("%s at address %d", mk.name, address), func(t *testing.T) {
				s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
				c := connectTo(t, s.Addr())
				lo := max(0, int(address)-1)
				hi := min(modbus.TableSize, int(address)+2)
				before := readBack(t, c, false, lo, hi)
				current := modbustest.HoldingRegisterAt(int(address))
				want := modbus.MaskWriteRegisterRequest{AndMask: mk.and, OrMask: mk.or}.Apply(current)
				if (want != current) != mk.changing {
					t.Fatalf("test case: %#04x becomes %#04x, which contradicts changing = %v", current, want, mk.changing)
				}

				r, err := c.MaskWriteRegister(context.Background(), address, mk.and, mk.or)

				wantOutcome(t, writeDone{r, err}, OutcomeConfirmed)
				after := readBack(t, c, false, lo, hi)
				expected := slices.Clone(before)
				expected[int(address)-lo] = want
				if !slices.Equal(after, expected) {
					t.Errorf("read-back from %d: %#04x, want %#04x", lo, after, expected)
				}
				if s.Requests() != 3 {
					t.Errorf("server received %d requests, want 3: read, one mask write, read-back", s.Requests())
				}
			})
		}
	}
}

func TestMaskWriteRegister_specificationExampleOnTheServer(t *testing.T) {
	// APP §6.16: register 5 (address 4) holds 0x12; And_Mask 0xF2 and
	// Or_Mask 0x25 make it 0x17.
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	if _, err := c.WriteSingleRegister(context.Background(), 4, 0x0012); err != nil {
		t.Fatalf("WriteSingleRegister: %v", err)
	}

	r, err := c.MaskWriteRegister(context.Background(), 4, 0x00F2, 0x0025)

	wantOutcome(t, writeDone{r, err}, OutcomeConfirmed)
	if want := []byte{0x16, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25}; !slices.Equal(r.Response.PDU, want) {
		t.Errorf("response PDU % X, want the echo % X", r.Response.PDU, want)
	}
	if got := readBack(t, c, false, 4, 5); !slices.Equal(got, []uint16{0x0017}) {
		t.Errorf("read-back %#04x, want 0x0017", got)
	}
}
