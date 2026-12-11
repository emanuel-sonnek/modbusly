package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// writeMethod is one of the write methods together with what a test needs
// to know about it.
type writeMethod struct {
	name string
	fc   byte
	// coils is true for the methods that write coils, false for holding
	// registers.
	coils bool
	// max is the largest quantity per request; 1 for the single writes.
	max int
	// write calls the method for n items from address; item address + i
	// gets the complement of its initial value on the deterministic
	// server, so that every written item changes.
	write func(c *Client, ctx context.Context, address uint16, n int) (WriteResult, error)
	// ack is the normal response to write(c, ctx, address, n).
	ack func(address uint16, n int) []byte
}

func newCoils(address uint16, n int) []bool {
	v := make([]bool, n)
	for i := range v {
		v[i] = !modbustest.CoilAt(int(address) + i)
	}
	return v
}

func newRegisters(address uint16, n int) []uint16 {
	v := make([]uint16, n)
	for i := range v {
		v[i] = ^modbustest.HoldingRegisterAt(int(address) + i)
	}
	return v
}

func be(vs ...uint16) []byte {
	var b []byte
	for _, v := range vs {
		b = append(b, byte(v>>8), byte(v))
	}
	return b
}

var writeMethods = []writeMethod{
	{
		name: "WriteSingleCoil", fc: 0x05, coils: true, max: 1,
		write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
			return c.WriteSingleCoil(ctx, a, newCoils(a, 1)[0])
		},
		ack: func(a uint16, n int) []byte {
			v := uint16(0x0000)
			if newCoils(a, 1)[0] {
				v = 0xFF00
			}
			return append([]byte{0x05}, be(a, v)...)
		},
	},
	{
		name: "WriteSingleRegister", fc: 0x06, max: 1,
		write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
			return c.WriteSingleRegister(ctx, a, newRegisters(a, 1)[0])
		},
		ack: func(a uint16, n int) []byte { return append([]byte{0x06}, be(a, newRegisters(a, 1)[0])...) },
	},
	{
		name: "WriteMultipleCoils", fc: 0x0F, coils: true, max: 1968,
		write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
			return c.WriteMultipleCoils(ctx, a, newCoils(a, n))
		},
		ack: func(a uint16, n int) []byte { return append([]byte{0x0F}, be(a, uint16(n))...) },
	},
	{
		name: "WriteMultipleRegisters", fc: 0x10, max: 123,
		write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
			return c.WriteMultipleRegisters(ctx, a, newRegisters(a, n))
		},
		ack: func(a uint16, n int) []byte { return append([]byte{0x10}, be(a, uint16(n))...) },
	},
	{
		// And_Mask 0x0000 writes Or_Mask (APP §6.16), here the complement.
		name: "MaskWriteRegister", fc: 0x16, max: 1,
		write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
			return c.MaskWriteRegister(ctx, a, 0x0000, newRegisters(a, 1)[0])
		},
		ack: func(a uint16, n int) []byte { return append([]byte{0x16}, be(a, 0x0000, newRegisters(a, 1)[0])...) },
	},
	{
		// Reads the range it writes; the write comes first (APP §6.17), so
		// the normal response carries the written values.
		name: "ReadWriteMultipleRegisters", fc: 0x17, max: 121,
		write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
			r, err := c.ReadWriteMultipleRegisters(ctx, a, uint16(n), a, newRegisters(a, n))
			return r.WriteResult, err
		},
		ack: func(a uint16, n int) []byte { return append([]byte{0x17, byte(2 * n)}, be(newRegisters(a, n)...)...) },
	},
}

// allWriteMethods adds the write methods whose items are not in the four
// data tables, fileRecordWrite and rawWrite, for the tests that do not read
// the written items back from those tables.
var allWriteMethods = append(slices.Clip(writeMethods), fileRecordWrite, rawWrite)

type writeDone struct {
	r   WriteResult
	err error
}

// goWrite runs a write method in a goroutine, so that the test goroutine
// can play the server meanwhile.
func goWrite(ctx context.Context, c *Client, m writeMethod, address uint16, n int) <-chan writeDone {
	ch := make(chan writeDone, 1)
	go func() {
		r, err := m.write(c, ctx, address, n)
		ch <- writeDone{r, err}
	}()
	return ch
}

func waitWrite(t *testing.T, ch <-chan writeDone) writeDone {
	t.Helper()
	select {
	case d := <-ch:
		return d
	case <-time.After(testTimeout):
		t.Fatal("write method did not return")
		return writeDone{}
	}
}

// wantOutcome asserts the outcome of a write and that the error is nil
// exactly for a confirmed write.
func wantOutcome(t *testing.T, d writeDone, want WriteOutcome) {
	t.Helper()
	if d.r.Outcome != want {
		t.Errorf("Outcome = %v, want %v (error: %v)", d.r.Outcome, want, d.err)
	}
	if (d.err == nil) != (want == OutcomeConfirmed) {
		t.Errorf("error = %v with outcome %v, want nil exactly when confirmed", d.err, want)
	}
}

// readBack reads the items of the written table from lo to hi - 1 and
// returns them as 0/1 for coils or as register values.
func readBack(t *testing.T, c *Client, coils bool, lo, hi int) []uint16 {
	t.Helper()
	if coils {
		r, err := c.ReadCoils(context.Background(), uint16(lo), uint16(hi-lo))
		if err != nil {
			t.Fatalf("read-back ReadCoils(%d, %d): %v", lo, hi-lo, err)
		}
		got := make([]uint16, len(r.Values))
		for i, on := range r.Values {
			if on {
				got[i] = 1
			}
		}
		return got
	}
	r, err := c.ReadHoldingRegisters(context.Background(), uint16(lo), uint16(hi-lo))
	if err != nil {
		t.Fatalf("read-back ReadHoldingRegisters(%d, %d): %v", lo, hi-lo, err)
	}
	return r.Values
}

// expectedTable returns what readBack must return from lo to hi - 1 after
// n items from address were written by a write method, or, if n is 0, if
// nothing was written.
func expectedTable(coils bool, lo, hi int, address uint16, n int) []uint16 {
	var want []uint16
	for a := lo; a < hi; a++ {
		written := a >= int(address) && a < int(address)+n
		switch {
		case coils && written && !modbustest.CoilAt(a), coils && !written && modbustest.CoilAt(a):
			want = append(want, 1)
		case coils:
			want = append(want, 0)
		case written:
			want = append(want, ^modbustest.HoldingRegisterAt(a))
		default:
			want = append(want, modbustest.HoldingRegisterAt(a))
		}
	}
	return want
}

func TestWriteMethods_readBackFromDeterministicServer(t *testing.T) {
	for _, m := range writeMethods {
		ranges := []struct {
			address uint16
			n       int
		}{
			{0, 1}, {1, 1}, {172, 1}, {0xFFFF, 1},
		}
		if m.max > 1 {
			ranges = append(ranges, []struct {
				address uint16
				n       int
			}{
				{1, 2}, {19, 10}, {1000, 7}, {1000, 8}, {1000, 9}, {1000, 17},
				{0, m.max}, {uint16(modbus.TableSize - m.max), m.max},
			}...)
		}
		for _, rg := range ranges {
			t.Run(fmt.Sprintf("%s writes %d items at address %d", m.name, rg.n, rg.address), func(t *testing.T) {
				s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
				c := connectTo(t, s.Addr())
				// The items next to the range must keep their values.
				lo := max(0, int(rg.address)-1)
				hi := min(modbus.TableSize, int(rg.address)+rg.n+1)
				if got, want := readBack(t, c, m.coils, lo, hi), expectedTable(m.coils, lo, hi, rg.address, 0); !slices.Equal(got, want) {
					t.Fatalf("before the write: %v, want the initial contents %v", got, want)
				}

				r, err := m.write(c, context.Background(), rg.address, rg.n)

				wantOutcome(t, writeDone{r, err}, OutcomeConfirmed)
				if got, want := readBack(t, c, m.coils, lo, hi), expectedTable(m.coils, lo, hi, rg.address, rg.n); !slices.Equal(got, want) {
					t.Errorf("read-back from %d: %v, want %v", lo, got, want)
				}
				if want := m.ack(rg.address, rg.n); !bytes.Equal(r.PDU.Data, want[1:]) || r.PDU.Function != modbus.FunctionCode(m.fc) {
					t.Errorf("Result.PDU = %+v, want the acknowledgement % X", r.PDU, want)
				}
				if r.Request.PDU[0] != m.fc || !timed(r.Result) || r.Deviations != nil {
					t.Errorf("Result = %+v, want the sent request with timing and no deviation", r.Result)
				}
				if got := s.Requests(); got != 3 {
					t.Errorf("server received %d requests, want 3: read, one write, read-back", got)
				}
			})
		}
	}
}

func TestWriteMethods_invalidRequestsAreNeverSent(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	tests := []struct {
		name    string
		write   func() (WriteResult, error)
		wantErr error
	}{
		{"no coils", func() (WriteResult, error) { return c.WriteMultipleCoils(context.Background(), 0, nil) }, modbus.ErrQuantity},
		{"1969 coils", func() (WriteResult, error) { return c.WriteMultipleCoils(context.Background(), 0, make([]bool, 1969)) }, modbus.ErrQuantity},
		{"65537 coils", func() (WriteResult, error) { return c.WriteMultipleCoils(context.Background(), 0, make([]bool, 65537)) }, modbus.ErrQuantity},
		{"two coils from the last address", func() (WriteResult, error) {
			return c.WriteMultipleCoils(context.Background(), 0xFFFF, make([]bool, 2))
		}, modbus.ErrAddressRange},
		{"no registers", func() (WriteResult, error) { return c.WriteMultipleRegisters(context.Background(), 0, []uint16{}) }, modbus.ErrQuantity},
		{"124 registers", func() (WriteResult, error) {
			return c.WriteMultipleRegisters(context.Background(), 0, make([]uint16, 124))
		}, modbus.ErrQuantity},
		{"123 registers ending past the last address", func() (WriteResult, error) {
			return c.WriteMultipleRegisters(context.Background(), 65536-122, make([]uint16, 123))
		}, modbus.ErrAddressRange},
	}
	for _, tt := range tests {
		t.Run(tt.name+" is rejected before sending", func(t *testing.T) {
			r, err := tt.write()

			wantTxError(t, err, false, tt.wantErr)
			wantOutcome(t, writeDone{r, err}, OutcomeNotSent)
			if r.Request.PDU != nil || !r.SentAt.IsZero() {
				t.Errorf("result = %+v, want nothing sent", r.Result)
			}
		})
	}

	// The connection is untouched, and a valid write is the first request
	// the server sees.
	if _, err := c.WriteSingleRegister(context.Background(), 0, 1); err != nil {
		t.Fatalf("valid write after rejected ones: %v", err)
	}
	if got := s.Requests(); got != 1 {
		t.Errorf("server received %d requests, want only the valid one", got)
	}
}

func TestWriteMethods_notSentWhenNotConnectedOrCancelled(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := newClient(t, s.Addr(), 0)
	for _, m := range allWriteMethods {
		r, err := m.write(c, context.Background(), 0, 1)
		wantTxError(t, err, false, ErrNotConnected)
		wantOutcome(t, writeDone{r, err}, OutcomeNotSent)
	}

	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, m := range allWriteMethods {
		r, err := m.write(c, ctx, 0, 1)
		wantTxError(t, err, false, context.Canceled)
		wantOutcome(t, writeDone{r, err}, OutcomeNotSent)
	}

	if got := s.Requests(); got != 0 {
		t.Errorf("server received %d requests, want none", got)
	}
	if got := readBack(t, c, true, 0, 1); !slices.Equal(got, expectedTable(true, 0, 1, 0, 0)) {
		t.Errorf("coil 0 = %v after unsent writes, want its initial value", got)
	}
}

func TestWriteMethods_exceptionResponsesFromDeterministicServer(t *testing.T) {
	// The server's data tables have 100 items, addresses 0-99, and its
	// files 100 records each.
	all := []byte{0x05, 0x06, 0x0F, 0x10, 0x15, 0x16, 0x17}
	tests := []struct {
		name    string
		cfg     modbustest.Config
		address uint16
		want    modbus.ExceptionCode
		outcome WriteOutcome
	}{
		{"the last address of the table is written", modbustest.Config{Size: 100}, 99, 0, OutcomeConfirmed},
		{"address 100 is missing", modbustest.Config{Size: 100}, 100, modbus.IllegalDataAddress, OutcomeRejected},
		{"function code not supported", modbustest.Config{Size: 100, Unsupported: all}, 0, modbus.IllegalFunction, OutcomeRejected},
		{"server failed while writing", modbustest.Config{Size: 100, Failing: all}, 0, modbus.ServerDeviceFailure, OutcomeUnknown},
	}
	for _, tt := range tests {
		for _, m := range allWriteMethods {
			if m.fc == rawWrite.fc {
				// The server gives raw requests no address range or
				// failure; TestRawRequest_againstDeterministicServer
				// covers their exceptions.
				continue
			}
			t.Run(m.name+": "+tt.name, func(t *testing.T) {
				s := modbustest.NewServer(t, tt.cfg)
				c := connectTo(t, s.Addr())

				r, err := m.write(c, context.Background(), tt.address, 1)

				wantOutcome(t, writeDone{r, err}, tt.outcome)
				if tt.want == 0 {
					return
				}
				wantTxError(t, err, true)
				var ee *modbus.ExceptionError
				if !errors.As(err, &ee) || *ee != (modbus.ExceptionError{Function: modbus.FunctionCode(m.fc), Code: tt.want}) {
					t.Fatalf("error = %v, want exception %#02x for function %#02x", err, tt.want, m.fc)
				}
				if want := []byte{m.fc | 0x80, byte(tt.want)}; !bytes.Equal(r.Response.PDU, want) {
					t.Errorf("Result.Response.PDU = % X, want the exception response % X", r.Response.PDU, want)
				}
				if st := c.Status(); st.State != StateConnected || !st.Responding {
					t.Errorf("status = %+v, want connected and responding after an exception response", st)
				}
				if s.Requests() != 1 {
					t.Errorf("server received %d requests, want 1: an exception is never retried", s.Requests())
				}
			})
		}
	}
}

// app7WriteOutcomes is the write outcome column of docs/compliance.md §7,
// written out independently of the implementation; every other code is
// unknown.
var app7WriteOutcomes = map[byte]WriteOutcome{
	0x01: OutcomeRejected,
	0x02: OutcomeRejected,
	0x03: OutcomeRejected,
	0x04: OutcomeUnknown,
	0x05: OutcomeAccepted,
	0x06: OutcomeRejected,
	0x08: OutcomeUnknown,
	0x0A: OutcomeRejected,
	0x0B: OutcomeUnknown,
}

func TestWriteMethods_outcomeOfEveryExceptionCode(t *testing.T) {
	for _, m := range allWriteMethods {
		t.Run(m.name, func(t *testing.T) {
			c, p := connected(t, 0)
			for code := range 256 {
				done := goWrite(context.Background(), c, m, 7, 1)
				p.reply(p.readADU(), []byte{m.fc | 0x80, byte(code)})

				d := waitWrite(t, done)

				want, ok := app7WriteOutcomes[byte(code)]
				if !ok {
					want = OutcomeUnknown
				}
				if d.r.Outcome != want {
					t.Errorf("exception %#02x: Outcome = %v, want %v", code, d.r.Outcome, want)
				}
				var ee *modbus.ExceptionError
				if !errors.As(d.err, &ee) || ee.Code != modbus.ExceptionCode(code) {
					t.Errorf("exception %#02x: error = %v, want *modbus.ExceptionError", code, d.err)
				}
			}
			p.expectSilence(50 * time.Millisecond)
		})
	}
}

func TestWriteMethods_malformedAcknowledgementsAreUnknown(t *testing.T) {
	coil, register, coils, registers := writeMethods[0], writeMethods[1], writeMethods[2], writeMethods[3]
	mask, readWrite := writeMethods[4], writeMethods[5]
	// Address 7 and 2 items for the multiple writes; complement values:
	// coil 7 is OFF initially (7 % 3 != 0), so the single coil writes ON.
	tests := []struct {
		name    string
		method  writeMethod
		resp    []byte
		wantErr error
	}{
		{"single coil: output value OFF instead of ON", coil, []byte{0x05, 0x00, 0x07, 0x00, 0x00}, modbus.ErrEcho},
		{"single coil: illegal output value 0x0001", coil, []byte{0x05, 0x00, 0x07, 0x00, 0x01}, modbus.ErrEcho},
		{"single coil: other output address", coil, []byte{0x05, 0x00, 0x08, 0xFF, 0x00}, modbus.ErrEcho},
		{"single coil: output value missing", coil, []byte{0x05, 0x00, 0x07}, modbus.ErrTruncated},
		{"single coil: answered by Write Single Register", coil, []byte{0x06, 0x00, 0x07, 0xFF, 0x00}, modbus.ErrFunctionCode},
		{"single register: other register value", register, append([]byte{0x06}, be(7, ^modbustest.HoldingRegisterAt(7)^1)...), modbus.ErrEcho},
		{"single register: trailing byte", register, append(append([]byte{0x06}, be(7, ^modbustest.HoldingRegisterAt(7))...), 0x00), modbus.ErrTrailingData},
		{"single register: exception response of 3 bytes", register, []byte{0x86, 0x02, 0x00}, modbus.ErrPDUSize},
		{"multiple coils: fewer outputs written", coils, []byte{0x0F, 0x00, 0x07, 0x00, 0x01}, modbus.ErrEcho},
		{"multiple coils: other starting address", coils, []byte{0x0F, 0x00, 0x06, 0x00, 0x02}, modbus.ErrEcho},
		{"multiple coils: whole request echoed", coils, []byte{0x0F, 0x00, 0x07, 0x00, 0x02, 0x01, 0x03}, modbus.ErrTrailingData},
		{"multiple coils: exception of Write Multiple Registers", coils, []byte{0x90, 0x02}, modbus.ErrFunctionCode},
		{"multiple registers: more registers written", registers, []byte{0x10, 0x00, 0x07, 0x00, 0x03}, modbus.ErrEcho},
		{"multiple registers: quantity missing", registers, []byte{0x10, 0x00, 0x07}, modbus.ErrTruncated},
		{"multiple registers: answered by Read Holding Registers", registers, []byte{0x03, 0x04, 0x00, 0x00, 0x00, 0x00}, modbus.ErrFunctionCode},
		{"mask write: other Or_Mask", mask, append([]byte{0x16}, be(7, 0x0000, ^modbustest.HoldingRegisterAt(7)^1)...), modbus.ErrEcho},
		{"mask write: other And_Mask", mask, append([]byte{0x16}, be(7, 0xFFFF, ^modbustest.HoldingRegisterAt(7))...), modbus.ErrEcho},
		{"mask write: other reference address", mask, append([]byte{0x16}, be(8, 0x0000, ^modbustest.HoldingRegisterAt(7))...), modbus.ErrEcho},
		{"mask write: answered with the new contents only", mask, append([]byte{0x16}, be(7, ^modbustest.HoldingRegisterAt(7))...), modbus.ErrTruncated},
		{"mask write: answered by Write Single Register", mask, append([]byte{0x06}, be(7, ^modbustest.HoldingRegisterAt(7))...), modbus.ErrFunctionCode},
		{"read/write: byte count of one register", readWrite, append([]byte{0x17, 0x02}, be(newRegisters(7, 1)...)...), modbus.ErrByteCount},
		{"read/write: values truncated", readWrite, append([]byte{0x17, 0x04}, be(newRegisters(7, 1)...)...), modbus.ErrTruncated},
		{"read/write: trailing byte", readWrite, append(append([]byte{0x17, 0x04}, be(newRegisters(7, 2)...)...), 0x00), modbus.ErrTrailingData},
		{"read/write: answered like Write Multiple Registers", readWrite, []byte{0x17, 0x00, 0x07, 0x00, 0x02}, modbus.ErrByteCount},
		{"read/write: no byte count", readWrite, []byte{0x17}, modbus.ErrTruncated},
		{"read/write: answered by Read Holding Registers", readWrite, append([]byte{0x03, 0x04}, be(newRegisters(7, 2)...)...), modbus.ErrFunctionCode},
		{"read/write: exception of Write Multiple Registers", readWrite, []byte{0x90, 0x02}, modbus.ErrFunctionCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goWrite(context.Background(), c, tt.method, 7, 2)
			p.reply(p.readADU(), tt.resp)

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, tt.wantErr)
			var pe *modbus.ProtocolError
			if !errors.As(d.err, &pe) {
				t.Errorf("error = %v, want a *modbus.ProtocolError", d.err)
			}
			if !bytes.Equal(d.r.Response.PDU, tt.resp) {
				t.Errorf("Result.Response.PDU = % X, want the raw response % X", d.r.Response.PDU, tt.resp)
			}

			// The write is not repeated, the framing is intact, and the
			// connection answers the next write.
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Fatalf("state = %v after a malformed acknowledgement, want connected", st.State)
			}
			next := goWrite(context.Background(), c, tt.method, 7, 2)
			p.reply(p.readADU(), tt.method.ack(7, 2))
			wantOutcome(t, waitWrite(t, next), OutcomeConfirmed)
		})
	}
}

func TestWriteMethods_correctAcknowledgementIsConfirmed(t *testing.T) {
	for _, m := range allWriteMethods {
		t.Run(m.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goWrite(context.Background(), c, m, 7, 2)
			req := p.readADU()
			// The unit identifier is not copied: a deviation, but the
			// write is still confirmed (TCP §4.4.1.3).
			p.send(mbap.ADU{TransactionID: req.TransactionID, UnitID: req.UnitID ^ 1, PDU: m.ack(7, 2)})

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeConfirmed)
			if len(d.r.Deviations) != 1 || d.r.Deviations[0].Field != "MBAP unit identifier" {
				t.Errorf("Deviations = %v, want the unit identifier", d.r.Deviations)
			}
		})
	}
}

// TestWriteMethods_ADR0003_failureAfterSendingIsUnknownAndNotRepeated: once
// a write was handed to TCP, a missing or unusable answer makes its outcome
// unknown, never failed or confirmed, and the write is sent exactly once,
// also after a reconnect (test set W1, W2).
func TestWriteMethods_ADR0003_failureAfterSendingIsUnknownAndNotRepeated(t *testing.T) {
	for _, m := range allWriteMethods {
		t.Run(m.name+": response timeout", func(t *testing.T) {
			c, p := connected(t, shortTimeout)
			done := goWrite(context.Background(), c, m, 7, 1)
			write := p.readADU()

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, ErrTimeout)
			p.expectSilence(50 * time.Millisecond)
			// A late acknowledgement is discarded; it confirms nothing
			// after the fact, and the next request is a new one.
			p.reply(write, m.ack(7, 1))
			next := goWrite(context.Background(), c, m, 7, 1)
			again := p.readADU()
			if again.TransactionID != write.TransactionID+1 {
				t.Errorf("next request has identifier %d, want %d", again.TransactionID, write.TransactionID+1)
			}
			p.reply(again, m.ack(7, 1))
			wantOutcome(t, waitWrite(t, next), OutcomeConfirmed)
			if st := c.Status(); st.Discarded != 1 {
				t.Errorf("Discarded = %d, want the late acknowledgement", st.Discarded)
			}
		})
		t.Run(m.name+": server closes after reading the request; reconnect does not replay it", func(t *testing.T) {
			s := newServer(t)
			c := newClient(t, s.addr(), 0)
			if err := c.Connect(context.Background()); err != nil {
				t.Fatalf("Connect: %v", err)
			}
			old := s.accept(t)
			done := goWrite(context.Background(), c, m, 7, 1)
			write := old.readADU()
			old.close()

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, ErrConnectionLost, io.EOF)
			waitState(t, c, StateLost)
			if err := c.Connect(context.Background()); err != nil {
				t.Fatalf("reconnect: %v", err)
			}
			p := s.accept(t)
			p.expectSilence(50 * time.Millisecond)
			read := goRead(c, readMethods[2], 4, 1)
			req := p.readADU()
			if req.PDU[0] != 0x03 || req.TransactionID != write.TransactionID+1 {
				t.Errorf("first request after reconnect: function 0x%02X, identifier %d; want the read with identifier %d",
					req.PDU[0], req.TransactionID, write.TransactionID+1)
			}
			p.reply(req, readResponse)
			waitRead(t, read)
		})
		t.Run(m.name+": Close while the write is outstanding", func(t *testing.T) {
			c, p := connected(t, 0)
			done := goWrite(context.Background(), c, m, 7, 1)
			p.readADU()

			c.Close()
			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, ErrClosed)
			p.expectClosed()
		})
		t.Run(m.name+": context ends after sending", func(t *testing.T) {
			c, p := connected(t, 0)
			ctx, cancel := context.WithCancel(context.Background())
			done := goWrite(ctx, c, m, 7, 1)
			write := p.readADU()

			cancel()
			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, context.Canceled)
			// The server may still apply and acknowledge the write; the
			// client does not send it again.
			p.reply(write, m.ack(7, 1))
			p.expectSilence(50 * time.Millisecond)
		})
	}
}

func TestWriteMethods_concurrentWritersAreAllApplied(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	var wg sync.WaitGroup
	for i := range 16 {
		m := writeMethods[i%len(writeMethods)]
		address := uint16(i * 200)
		wg.Go(func() {
			if r, err := m.write(c, context.Background(), address, min(m.max, 10)); err != nil || r.Outcome != OutcomeConfirmed {
				t.Errorf("%s(%d): %v, %v", m.name, address, r.Outcome, err)
			}
		})
	}
	wg.Wait()
	for i := range 16 {
		m := writeMethods[i%len(writeMethods)]
		address := uint16(i * 200)
		n := min(m.max, 10)
		if got, want := readBack(t, c, m.coils, int(address), int(address)+10), expectedTable(m.coils, int(address), int(address)+10, address, n); !slices.Equal(got, want) {
			t.Errorf("%s(%d): read-back %v, want %v", m.name, address, got, want)
		}
	}
	if got := s.Requests(); got != 32 {
		t.Errorf("server received %d requests, want 16 writes and 16 reads", got)
	}
}

func Test_writeOutcome(t *testing.T) {
	sent := func(err error) error { return &TransactionError{Sent: true, TransactionID: 1, Err: err} }
	exception := func(code modbus.ExceptionCode) error {
		return sent(&modbus.ExceptionError{Function: modbus.WriteSingleRegister, Code: code})
	}
	tests := []struct {
		name string
		err  error
		want WriteOutcome
	}{
		{"normal response", nil, OutcomeConfirmed},
		{"invalid request", &TransactionError{Err: modbus.ErrQuantity}, OutcomeNotSent},
		{"not connected", &TransactionError{Err: ErrNotConnected}, OutcomeNotSent},
		{"cancelled before sending", &TransactionError{Err: context.Canceled}, OutcomeNotSent},
		{"cancelled after sending", sent(context.Canceled), OutcomeUnknown},
		{"timeout after sending", sent(ErrTimeout), OutcomeUnknown},
		{"connection lost after sending", sent(fmt.Errorf("%w: %w", ErrConnectionLost, io.EOF)), OutcomeUnknown},
		{"closed after sending", sent(ErrClosed), OutcomeUnknown},
		{"echo mismatch", sent(&modbus.ProtocolError{Kind: modbus.ErrEcho}), OutcomeUnknown},
		{"wrong function code", sent(&modbus.ProtocolError{Kind: modbus.ErrFunctionCode}), OutcomeUnknown},
		{"an error that is not a TransactionError", errors.New("other"), OutcomeUnknown},
		{"exception 01", exception(0x01), OutcomeRejected},
		{"exception 04", exception(0x04), OutcomeUnknown},
		{"exception 05", exception(0x05), OutcomeAccepted},
		{"exception 0B", exception(0x0B), OutcomeUnknown},
		{"exception FF", exception(0xFF), OutcomeUnknown},
		{"exception of an unsent request is still not sent", &TransactionError{Err: &modbus.ExceptionError{Code: 0x01}}, OutcomeNotSent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := writeOutcome(tt.err); got != tt.want {
				t.Errorf("writeOutcome(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
	for code := range 256 {
		want, ok := app7WriteOutcomes[byte(code)]
		if !ok {
			want = OutcomeUnknown
		}
		if got := writeOutcome(exception(modbus.ExceptionCode(code))); got != want {
			t.Errorf("exception %#02x: outcome %v, want %v", code, got, want)
		}
	}
}

func TestWriteOutcome_String(t *testing.T) {
	tests := []struct {
		o    WriteOutcome
		want string
	}{
		{OutcomeUnknown, "unknown"},
		{OutcomeNotSent, "not sent"},
		{OutcomeConfirmed, "confirmed"},
		{OutcomeRejected, "rejected"},
		{OutcomeAccepted, "accepted"},
		{WriteOutcome(99), "WriteOutcome(99)"},
	}
	for _, tt := range tests {
		if got := tt.o.String(); got != tt.want {
			t.Errorf("WriteOutcome(%d).String() = %q, want %q", int(tt.o), got, tt.want)
		}
	}
	var zero WriteResult
	if zero.Outcome != OutcomeUnknown {
		t.Errorf("zero WriteResult has outcome %v, want unknown", zero.Outcome)
	}
}
