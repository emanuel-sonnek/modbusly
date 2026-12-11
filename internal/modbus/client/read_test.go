package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// readMethod is one of the four read methods together with what a test
// needs to know about it.
type readMethod struct {
	name string
	fc   byte
	max  uint16
	// read calls the method; exactly one of the value slices is used.
	read func(c *Client, ctx context.Context, address, quantity uint16) readOutcome
	// bitAt or registerAt is the deterministic server's data table.
	bitAt      func(int) bool
	registerAt func(int) uint16
}

type readOutcome struct {
	result    Result
	bits      []bool
	registers []uint16
	err       error
}

func (o readOutcome) hasValues() bool { return o.bits != nil || o.registers != nil }

var readMethods = []readMethod{
	{
		name: "ReadCoils", fc: 0x01, max: 2000, bitAt: modbustest.CoilAt,
		read: func(c *Client, ctx context.Context, a, q uint16) readOutcome {
			r, err := c.ReadCoils(ctx, a, q)
			return readOutcome{result: r.Result, bits: r.Values, err: err}
		},
	},
	{
		name: "ReadDiscreteInputs", fc: 0x02, max: 2000, bitAt: modbustest.DiscreteInputAt,
		read: func(c *Client, ctx context.Context, a, q uint16) readOutcome {
			r, err := c.ReadDiscreteInputs(ctx, a, q)
			return readOutcome{result: r.Result, bits: r.Values, err: err}
		},
	},
	{
		name: "ReadHoldingRegisters", fc: 0x03, max: 125, registerAt: modbustest.HoldingRegisterAt,
		read: func(c *Client, ctx context.Context, a, q uint16) readOutcome {
			r, err := c.ReadHoldingRegisters(ctx, a, q)
			return readOutcome{result: r.Result, registers: r.Values, err: err}
		},
	},
	{
		name: "ReadInputRegisters", fc: 0x04, max: 125, registerAt: modbustest.InputRegisterAt,
		read: func(c *Client, ctx context.Context, a, q uint16) readOutcome {
			r, err := c.ReadInputRegisters(ctx, a, q)
			return readOutcome{result: r.Result, registers: r.Values, err: err}
		},
	},
}

// checkValues fails unless o holds the server's values of m for the range.
func (m readMethod) checkValues(t *testing.T, o readOutcome, address, quantity uint16) {
	t.Helper()
	if m.bitAt != nil {
		want := make([]bool, quantity)
		for i := range want {
			want[i] = m.bitAt(int(address) + i)
		}
		if !slices.Equal(o.bits, want) || o.registers != nil {
			t.Errorf("%s(%d, %d) values = %v, want %v", m.name, address, quantity, o.bits, want)
		}
		return
	}
	want := make([]uint16, quantity)
	for i := range want {
		want[i] = m.registerAt(int(address) + i)
	}
	if !slices.Equal(o.registers, want) || o.bits != nil {
		t.Errorf("%s(%d, %d) values = %#04x, want %#04x", m.name, address, quantity, o.registers, want)
	}
}

// connectTo returns a client connected to addr; it is closed when the test
// ends.
func connectTo(t *testing.T, addr string) *Client {
	t.Helper()
	c := newClient(t, addr, 0)
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c
}

// goRead runs a read method in a goroutine, so that the test goroutine can
// play the server meanwhile.
func goRead(c *Client, m readMethod, address, quantity uint16) <-chan readOutcome {
	ch := make(chan readOutcome, 1)
	go func() { ch <- m.read(c, context.Background(), address, quantity) }()
	return ch
}

func waitRead(t *testing.T, ch <-chan readOutcome) readOutcome {
	t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(testTimeout):
		t.Fatal("read method did not return")
		return readOutcome{}
	}
}

func TestReadMethods_againstDeterministicServer(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	for _, m := range readMethods {
		ranges := []struct{ address, quantity uint16 }{
			{0, 1},
			{19, 19},
			{1000, 7},
			{1000, 8},
			{1000, 9},
			{1000, 17},
			{0, m.max},
			{0xFFFF, 1},
			{uint16(modbus.TableSize - int(m.max)), m.max},
		}
		for _, rg := range ranges {
			t.Run(fmt.Sprintf("%s reads %d items from address %d", m.name, rg.quantity, rg.address), func(t *testing.T) {
				o := m.read(c, context.Background(), rg.address, rg.quantity)

				if o.err != nil {
					t.Fatalf("%s: %v", m.name, o.err)
				}
				m.checkValues(t, o, rg.address, rg.quantity)
				wantRequest := []byte{m.fc, byte(rg.address >> 8), byte(rg.address), byte(rg.quantity >> 8), byte(rg.quantity)}
				if !bytes.Equal(o.result.Request.PDU, wantRequest) {
					t.Errorf("request PDU = % X, want % X", o.result.Request.PDU, wantRequest)
				}
				if o.result.PDU.Function != modbus.FunctionCode(m.fc) || o.result.Deviations != nil || !timed(o.result) {
					t.Errorf("Result = function %#02x, deviations %v, sent %v, received %v; want %#02x, none, both in order",
						o.result.PDU.Function, o.result.Deviations, o.result.SentAt, o.result.ReceivedAt, m.fc)
				}
			})
		}
	}
	if got, want := s.Requests(), int64(len(readMethods)*9); got != want {
		t.Errorf("server received %d requests, want one per read (%d)", got, want)
	}
}

func TestReadMethods_invalidRequestsAreNeverSent(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	for _, m := range readMethods {
		tests := []struct {
			name              string
			address, quantity uint16
			wantErr           error
		}{
			{"quantity 0", 0, 0, modbus.ErrQuantity},
			{"maximum quantity + 1", 0, m.max + 1, modbus.ErrQuantity},
			{"quantity 0xFFFF", 0, 0xFFFF, modbus.ErrQuantity},
			{"two items from the last address", 0xFFFF, 2, modbus.ErrAddressRange},
			{"maximum quantity ending past the last address", uint16(modbus.TableSize - int(m.max) + 1), m.max, modbus.ErrAddressRange},
		}
		for _, tt := range tests {
			t.Run(m.name+": "+tt.name+" is rejected before sending", func(t *testing.T) {
				o := m.read(c, context.Background(), tt.address, tt.quantity)

				wantTxError(t, o.err, false, tt.wantErr)
				if o.hasValues() || o.result.Request.PDU != nil || !o.result.SentAt.IsZero() {
					t.Errorf("result = %+v, want nothing sent and no values", o.result)
				}
			})
		}
	}

	// The connection is untouched, and a valid read is the first request
	// the server sees.
	if _, err := c.ReadHoldingRegisters(context.Background(), 0, 1); err != nil {
		t.Fatalf("valid read after rejected ones: %v", err)
	}
	if got := s.Requests(); got != 1 {
		t.Errorf("server received %d requests, want only the valid one", got)
	}
}

func TestReadMethods_exceptionResponses(t *testing.T) {
	// The server's data tables have 100 items, addresses 0-99, as in the
	// APP §7 example of exception 02.
	tests := []struct {
		name     string
		cfg      modbustest.Config
		address  uint16
		quantity uint16
		want     modbus.ExceptionCode
	}{
		{"APP §7: 4 items from address 96 are within the table", modbustest.Config{Size: 100}, 96, 4, 0},
		{"APP §7: 5 items from address 96 reach the missing address 100", modbustest.Config{Size: 100}, 96, 5, modbus.IllegalDataAddress},
		{"function code not supported by the server", modbustest.Config{Size: 100, Unsupported: []byte{1, 2, 3, 4}}, 0, 1, modbus.IllegalFunction},
		{"server failed to perform the read", modbustest.Config{Size: 100, Failing: []byte{1, 2, 3, 4}}, 0, 1, modbus.ServerDeviceFailure},
	}
	for _, tt := range tests {
		s := modbustest.NewServer(t, tt.cfg)
		c := connectTo(t, s.Addr())
		for _, m := range readMethods {
			t.Run(m.name+": "+tt.name, func(t *testing.T) {
				o := m.read(c, context.Background(), tt.address, tt.quantity)

				if tt.want == 0 {
					if o.err != nil {
						t.Fatalf("%s: %v", m.name, o.err)
					}
					m.checkValues(t, o, tt.address, tt.quantity)
					return
				}
				wantTxError(t, o.err, true)
				var ee *modbus.ExceptionError
				if !errors.As(o.err, &ee) || *ee != (modbus.ExceptionError{Function: modbus.FunctionCode(m.fc), Code: tt.want}) {
					t.Fatalf("error = %v, want exception %#02x for function %#02x", o.err, tt.want, m.fc)
				}
				if o.hasValues() {
					t.Errorf("values returned together with an exception")
				}
				if want := []byte{m.fc | 0x80, byte(tt.want)}; !bytes.Equal(o.result.Response.PDU, want) {
					t.Errorf("Result.Response.PDU = % X, want the exception response % X", o.result.Response.PDU, want)
				}
				if st := c.Status(); st.State != StateConnected || !st.Responding {
					t.Errorf("status = %+v, want connected and responding after an exception response", st)
				}
			})
		}
	}
}

func TestReadMethods_malformedResponsesYieldProtocolErrors(t *testing.T) {
	coils, inputs, holding, input := readMethods[0], readMethods[1], readMethods[2], readMethods[3]
	tests := []struct {
		name     string
		method   readMethod
		quantity uint16
		resp     []byte
		wantErr  error
	}{
		{"coils: byte count too small", coils, 10, []byte{0x01, 0x01, 0xFF}, modbus.ErrByteCount},
		{"coils: byte count too large", coils, 10, []byte{0x01, 0x03, 0xFF, 0x03, 0x00}, modbus.ErrByteCount},
		{"coils: byte count missing", coils, 10, []byte{0x01}, modbus.ErrTruncated},
		{"coils: data truncated", coils, 10, []byte{0x01, 0x02, 0xFF}, modbus.ErrTruncated},
		{"coils: trailing byte", coils, 10, []byte{0x01, 0x02, 0xFF, 0x03, 0x00}, modbus.ErrTrailingData},
		{"coils: answered by function code 0x02", coils, 10, []byte{0x02, 0x02, 0xFF, 0x03}, modbus.ErrFunctionCode},
		{"discrete inputs: byte count of 8 inputs for 9", inputs, 9, []byte{0x02, 0x01, 0xFF}, modbus.ErrByteCount},
		{"discrete inputs: exception of function code 0x01", inputs, 9, []byte{0x81, 0x02}, modbus.ErrFunctionCode},
		{"holding registers: byte count of one register for two", holding, 2, []byte{0x03, 0x02, 0x12, 0x34}, modbus.ErrByteCount},
		{"holding registers: odd byte count", holding, 2, []byte{0x03, 0x03, 0x12, 0x34, 0x56}, modbus.ErrByteCount},
		{"holding registers: half a register missing", holding, 2, []byte{0x03, 0x04, 0x12, 0x34, 0x56}, modbus.ErrTruncated},
		{"holding registers: trailing byte", holding, 2, []byte{0x03, 0x04, 0x12, 0x34, 0x56, 0x78, 0x9A}, modbus.ErrTrailingData},
		{"holding registers: answered by function code 0x04", holding, 2, []byte{0x04, 0x04, 0x12, 0x34, 0x56, 0x78}, modbus.ErrFunctionCode},
		{"input registers: byte count 0", input, 1, []byte{0x04, 0x00}, modbus.ErrByteCount},
		{"input registers: exception response of 3 bytes", input, 1, []byte{0x84, 0x02, 0x00}, modbus.ErrPDUSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goRead(c, tt.method, 0, tt.quantity)
			p.reply(p.readADU(), tt.resp)

			o := waitRead(t, done)

			wantTxError(t, o.err, true, tt.wantErr)
			var pe *modbus.ProtocolError
			if !errors.As(o.err, &pe) {
				t.Errorf("error = %v, want a *modbus.ProtocolError", o.err)
			}
			if o.hasValues() {
				t.Errorf("values returned together with a protocol error")
			}
			if !bytes.Equal(o.result.Response.PDU, tt.resp) {
				t.Errorf("Result.Response.PDU = % X, want the raw response % X", o.result.Response.PDU, tt.resp)
			}

			// The framing is intact, so the connection stays open and
			// answers the next read.
			if st := c.Status(); st.State != StateConnected {
				t.Fatalf("state = %v after a malformed response, want connected", st.State)
			}
			next := goRead(c, holding, 4, 1)
			p.reply(p.readADU(), readResponse)
			if o := waitRead(t, next); o.err != nil || !slices.Equal(o.registers, []uint16{0x1234}) {
				t.Errorf("next read = %v, %v, want [0x1234], nil", o.registers, o.err)
			}
		})
	}
}

func TestReadCoils_deviationsAreReportedWithTheValues(t *testing.T) {
	c, p := connected(t, 0)
	done := goRead(c, readMethods[0], 0, 3)
	req := p.readADU()
	// 0xFD = 1111 1101: coils 0-2 are ON, OFF, ON; bits 3-7 should be 0.
	// The unit identifier is not copied either.
	p.send(mbap.ADU{TransactionID: req.TransactionID, UnitID: 0x01, PDU: []byte{0x01, 0x01, 0xFD}})

	o := waitRead(t, done)

	if o.err != nil || !slices.Equal(o.bits, []bool{true, false, true}) {
		t.Fatalf("ReadCoils = %v, %v, want [true false true], nil", o.bits, o.err)
	}
	var fields []string
	for _, d := range o.result.Deviations {
		fields = append(fields, d.Field)
	}
	if want := []string{"MBAP unit identifier", "coil status padding"}; !slices.Equal(fields, want) {
		t.Errorf("deviations = %v, want %v", o.result.Deviations, want)
	}
}

func TestReadMethods_notSentWhenNotConnectedOrCancelled(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := newClient(t, s.Addr(), 0)
	for _, m := range readMethods {
		o := m.read(c, context.Background(), 0, 1)
		wantTxError(t, o.err, false, ErrNotConnected)
	}

	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, m := range readMethods {
		o := m.read(c, ctx, 0, 1)
		wantTxError(t, o.err, false, context.Canceled)
		if o.hasValues() {
			t.Errorf("%s returned values without sending", m.name)
		}
	}

	if _, err := c.ReadCoils(context.Background(), 0, 1); err != nil {
		t.Fatalf("ReadCoils: %v", err)
	}
	if got := s.Requests(); got != 1 {
		t.Errorf("server received %d requests, want only the last one", got)
	}
}

func TestReadMethods_concurrentCallersGetTheirOwnValues(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	var wg sync.WaitGroup
	for i := range 16 {
		m := readMethods[i%len(readMethods)]
		address := uint16(i * 100)
		wg.Go(func() {
			o := m.read(c, context.Background(), address, 10)
			if o.err != nil {
				t.Errorf("%s(%d, 10): %v", m.name, address, o.err)
				return
			}
			m.checkValues(t, o, address, 10)
		})
	}
	wg.Wait()
}
