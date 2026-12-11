package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// readWriteValues returns what a Read/Write Multiple Registers request
// that writes newRegisters(writeAddress, n) must read from the deterministic
// server: the written values where the ranges overlap, since the write
// comes first (APP §6.17), and the initial contents elsewhere.
func readWriteValues(readAddress uint16, readQuantity int, writeAddress uint16, n int) []uint16 {
	written := newRegisters(writeAddress, n)
	want := make([]uint16, readQuantity)
	for i := range want {
		a := int(readAddress) + i
		if off := a - int(writeAddress); off >= 0 && off < n {
			want[i] = written[off]
		} else {
			want[i] = modbustest.HoldingRegisterAt(a)
		}
	}
	return want
}

func TestReadWriteMultipleRegisters_writeBeforeReadOnDeterministicServer(t *testing.T) {
	tests := []struct {
		name         string
		readAddress  uint16
		readQuantity int
		writeAddress uint16
		n            int
	}{
		{"disjoint, read below write", 0, 10, 100, 10},
		{"disjoint, read above write", 500, 3, 100, 1},
		{"read overlaps the start of the write", 95, 10, 100, 10},
		{"read overlaps the end of the write", 105, 10, 100, 10},
		{"read inside the write", 102, 3, 100, 10},
		{"write inside the read", 90, 30, 100, 10},
		{"identical ranges", 100, 10, 100, 10},
		{"identical ranges at the maximum write quantity", 2000, 121, 2000, 121},
		{"both maxima, read at the end of the table", modbus.TableSize - 125, 125, 0, 121},
		{"both maxima, write at the end of the table", 0, 125, modbus.TableSize - 121, 121},
		{"one register each at the last address", 0xFFFF, 1, 0xFFFF, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
			c := connectTo(t, s.Addr())

			r, err := c.ReadWriteMultipleRegisters(context.Background(),
				tt.readAddress, uint16(tt.readQuantity), tt.writeAddress, newRegisters(tt.writeAddress, tt.n))

			wantOutcome(t, writeDone{r.WriteResult, err}, OutcomeConfirmed)
			if want := readWriteValues(tt.readAddress, tt.readQuantity, tt.writeAddress, tt.n); !slices.Equal(r.Values, want) {
				t.Errorf("Values = %#04x, want %#04x", r.Values, want)
			}
			// The write range and its neighbours, read back on their own.
			lo := max(0, int(tt.writeAddress)-1)
			hi := min(modbus.TableSize, int(tt.writeAddress)+tt.n+1)
			if got, want := readBack(t, c, false, lo, hi), expectedTable(false, lo, hi, tt.writeAddress, tt.n); !slices.Equal(got, want) {
				t.Errorf("read-back from %d: %#04x, want %#04x", lo, got, want)
			}
			if s.Requests() != 2 {
				t.Errorf("server received %d requests, want 2: one read/write, read-back", s.Requests())
			}
		})
	}
}

func TestReadWriteMultipleRegisters_invalidRequestsAreNeverSent(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	tests := []struct {
		name         string
		readAddress  uint16
		readQuantity uint16
		writeAddress uint16
		n            int
		wantErr      error
	}{
		{"read 0", 0, 0, 0, 1, modbus.ErrQuantity},
		{"read 126", 0, 126, 0, 1, modbus.ErrQuantity},
		{"write 0", 0, 1, 0, 0, modbus.ErrQuantity},
		{"write 122, within the read limit", 0, 1, 0, 122, modbus.ErrQuantity},
		{"read range past the last address", 0xFFFF, 2, 0, 1, modbus.ErrAddressRange},
		{"write range past the last address", 0, 1, 0xFFFF, 2, modbus.ErrAddressRange},
		{"read 125 ending past the last address", modbus.TableSize - 124, 125, 0, 1, modbus.ErrAddressRange},
		{"write 121 ending past the last address", 0, 1, modbus.TableSize - 120, 121, modbus.ErrAddressRange},
	}
	for _, tt := range tests {
		t.Run(tt.name+" is rejected before sending", func(t *testing.T) {
			r, err := c.ReadWriteMultipleRegisters(context.Background(), tt.readAddress, tt.readQuantity, tt.writeAddress, make([]uint16, tt.n))

			wantTxError(t, err, false, tt.wantErr)
			wantOutcome(t, writeDone{r.WriteResult, err}, OutcomeNotSent)
			if r.Values != nil || r.Request.PDU != nil || !r.SentAt.IsZero() {
				t.Errorf("result = %+v, want nothing sent and no values", r)
			}
		})
	}
	if got := s.Requests(); got != 0 {
		t.Errorf("server received %d requests, want none", got)
	}
}

func TestReadWriteMultipleRegisters_rejectedRangeWritesNothing(t *testing.T) {
	// The server's table has 100 registers, addresses 0-99. As APP Figure
	// 27 requires, it checks both ranges before writing, so exception 02
	// means nothing was written, whichever range is invalid.
	tests := []struct {
		name         string
		readAddress  uint16
		writeAddress uint16
	}{
		{"read range beyond the table", 98, 0},
		{"write range beyond the table", 0, 98},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, modbustest.Config{Size: 100})
			c := connectTo(t, s.Addr())

			// Read and write 4 registers each; one of the ranges ends at
			// address 101.
			r, err := c.ReadWriteMultipleRegisters(context.Background(), tt.readAddress, 4, tt.writeAddress, newRegisters(tt.writeAddress, 4))

			wantOutcome(t, writeDone{r.WriteResult, err}, OutcomeRejected)
			var ee *modbus.ExceptionError
			if !errors.As(err, &ee) || ee.Code != modbus.IllegalDataAddress || r.Values != nil {
				t.Errorf("error %v, values %v; want exception 02 and no values", err, r.Values)
			}
			if got, want := readBack(t, c, false, 0, 100), expectedTable(false, 0, 100, 0, 0); !slices.Equal(got, want) {
				t.Errorf("table changed by a rejected request")
			}
		})
	}
}

func TestReadWriteMultipleRegisters_malformedResponsesYieldNoValues(t *testing.T) {
	// Reads 2 registers at address 3, writes 1 at address 14.
	tests := []struct {
		name    string
		resp    []byte
		wantErr error
	}{
		{"byte count of the quantity to write", []byte{0x17, 0x02, 0x00, 0x01}, modbus.ErrByteCount},
		{"odd byte count", []byte{0x17, 0x03, 0x00, 0x01, 0x00}, modbus.ErrByteCount},
		{"values truncated", []byte{0x17, 0x04, 0x00, 0x01, 0x00}, modbus.ErrTruncated},
		{"trailing byte", []byte{0x17, 0x04, 0x00, 0x01, 0x00, 0x02, 0x00}, modbus.ErrTrailingData},
		{"echo of the write like Write Multiple Registers", []byte{0x17, 0x00, 0x0E, 0x00, 0x01}, modbus.ErrByteCount},
		{"answered by Read Holding Registers", []byte{0x03, 0x04, 0x00, 0x01, 0x00, 0x02}, modbus.ErrFunctionCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := make(chan struct{})
			var r ReadWriteResult
			var err error
			go func() {
				defer close(done)
				r, err = c.ReadWriteMultipleRegisters(context.Background(), 3, 2, 14, []uint16{0xABCD})
			}()
			req := p.readADU()
			if want := []byte{0x17, 0x00, 0x03, 0x00, 0x02, 0x00, 0x0E, 0x00, 0x01, 0x02, 0xAB, 0xCD}; !slices.Equal(req.PDU, want) {
				t.Errorf("request PDU % X, want % X", req.PDU, want)
			}
			p.reply(req, tt.resp)
			select {
			case <-done:
			case <-time.After(testTimeout):
				t.Fatal("ReadWriteMultipleRegisters did not return")
			}

			wantOutcome(t, writeDone{r.WriteResult, err}, OutcomeUnknown)
			wantTxError(t, err, true, tt.wantErr)
			if r.Values != nil {
				t.Errorf("Values = %v with a malformed response, want nil", r.Values)
			}
			if !slices.Equal(r.Response.PDU, tt.resp) {
				t.Errorf("Result.Response.PDU = % X, want the raw response % X", r.Response.PDU, tt.resp)
			}
			// Not repeated, and the connection stays usable.
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Errorf("state = %v, want connected", st.State)
			}
		})
	}
}

func TestReadWriteMultipleRegisters_exceptionResponsesCarryNoValues(t *testing.T) {
	c, p := connected(t, 0)
	for code := range 256 {
		t.Run(fmt.Sprintf("exception 0x%02X", code), func(t *testing.T) {
			done := make(chan ReadWriteResult, 1)
			go func() {
				r, _ := c.ReadWriteMultipleRegisters(context.Background(), 3, 2, 14, []uint16{1})
				done <- r
			}()
			p.reply(p.readADU(), []byte{0x97, byte(code)})
			r := <-done

			want, ok := app7WriteOutcomes[byte(code)]
			if !ok {
				want = OutcomeUnknown
			}
			if r.Outcome != want || r.Values != nil {
				t.Errorf("outcome %v, values %v; want %v and no values", r.Outcome, r.Values, want)
			}
		})
	}
}
