//go:build interop_pymodbus || interop_libmodbus

package interop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// testServer is an independent Modbus TCP test server: its name, the
// environment variable that holds its "host:port", and the script that
// starts it and sets that variable.
type testServer struct {
	name, addressEnv, script string
}

// Devices of both test servers by unit identifier, as pymodbus/server.py
// and libmodbus/server.c configure them (docs/testing.md, "Fixture").
const (
	// referenceUnit serves the fixture at every address 0–65535 of all
	// four tables; its holding registers are read-only (with libmodbus,
	// its coils too).
	referenceUnit uint8 = 1
	// smallUnit serves the inverted fixture at addresses 0–smallSize-1 and
	// answers a request that starts at forcedExceptionBase + code with
	// exception code.
	smallUnit uint8 = 2
	// scratchUnit is a writable copy of referenceUnit; only the write tests
	// use it.
	scratchUnit uint8 = 3
	// noDeviceUnit has no device on either server.
	noDeviceUnit uint8 = 4

	smallSize           = 1024
	forcedExceptionBase = 900
)

// The fixture: the value of each item as a function of its zero-based
// address. pymodbus/server.py and libmodbus/server.c have their own
// implementations; any difference between a server's and this one, or a
// value the server stores, encodes or addresses differently, fails the
// tests. The bit patterns repeat every 21 and 55
// items, never every 8, so a bit packed into the wrong position is detected;
// the register functions multiply by an odd number, so every address has a
// different value and an off-by-one address is detected.
func coilAt(a int) bool              { return a%3 == 0 || a%7 == 2 }
func discreteInputAt(a int) bool     { return a%5 == 1 || a%11 == 4 }
func holdingRegisterAt(a int) uint16 { return uint16((a*7919 + 0x1234) % 0x10000) }
func inputRegisterAt(a int) uint16   { return uint16((a*40503 + 0xBEEF) % 0x10000) }

// bitsOn returns the fixture f as unit serves it: smallUnit inverts every
// bit, so that an answer from the wrong device is detected.
func bitsOn(unit uint8, f func(int) bool) func(int) bool {
	if unit != smallUnit {
		return f
	}
	return func(a int) bool { return !f(a) }
}

// registersOn returns the fixture f as unit serves it: smallUnit inverts
// every register.
func registersOn(unit uint8, f func(int) uint16) func(int) uint16 {
	if unit != smallUnit {
		return f
	}
	return func(a int) uint16 { return ^f(a) }
}

// span is count consecutive addresses starting at first.
type span struct{ first, count int }

func (s span) String() string {
	return fmt.Sprintf("address %d quantity %d", s.first, s.count)
}

// around returns the n items starting at address plus the neighbour on each
// side that exists, so that a read-back of a write also shows that nothing
// beside its target changed.
func around(address uint16, n int) span {
	first := max(int(address)-1, 0)
	last := min(int(address)+n, 0xFFFF)
	return span{first, last - first + 1}
}

// bitTable is a bit table as the tests read it.
type bitTable struct {
	name     string
	function modbus.FunctionCode
	read     func(*client.Client, context.Context, uint16, uint16) (client.BitsResult, error)
	fixture  func(int) bool
}

// registerTable is a register table as the tests read it.
type registerTable struct {
	name     string
	function modbus.FunctionCode
	read     func(*client.Client, context.Context, uint16, uint16) (client.RegistersResult, error)
	fixture  func(int) uint16
}

var (
	coilTable          = bitTable{"read coils", modbus.ReadCoils, (*client.Client).ReadCoils, coilAt}
	discreteInputTable = bitTable{"read discrete inputs", modbus.ReadDiscreteInputs, (*client.Client).ReadDiscreteInputs, discreteInputAt}
	holdingTable       = registerTable{"read holding registers", modbus.ReadHoldingRegisters, (*client.Client).ReadHoldingRegisters, holdingRegisterAt}
	inputRegisterTable = registerTable{"read input registers", modbus.ReadInputRegisters, (*client.Client).ReadInputRegisters, inputRegisterAt}
	bitTables          = []bitTable{coilTable, discreteInputTable}
	registerTables     = []registerTable{holdingTable, inputRegisterTable}
)

// readSpan reads s through c and fails the test unless the read succeeds
// with exactly s.count values and no protocol deviation.
func (tb bitTable) readSpan(t *testing.T, c *client.Client, s span) []bool {
	t.Helper()
	r, err := tb.read(c, t.Context(), uint16(s.first), uint16(s.count))
	return checkRead(t, s, r.Values, r.Result, err)
}

// readSpan reads s through c like bitTable.readSpan.
func (tb registerTable) readSpan(t *testing.T, c *client.Client, s span) []uint16 {
	t.Helper()
	r, err := tb.read(c, t.Context(), uint16(s.first), uint16(s.count))
	return checkRead(t, s, r.Values, r.Result, err)
}

func checkRead[V any](t *testing.T, s span, values []V, r client.Result, err error) []V {
	t.Helper()
	if err != nil {
		t.Fatalf("read %v: %v", s, err)
	}
	if len(values) != s.count {
		t.Fatalf("read %v: %d values, want %d", s, len(values), s.count)
	}
	checkNoDeviations(t, r)
	return values
}

// readOperation sends one read function code; it returns the number of
// values decoded.
type readOperation struct {
	name     string
	function modbus.FunctionCode
	read     func(ctx context.Context, c *client.Client, address, quantity uint16) (int, error)
}

func readOperations() []readOperation {
	var ops []readOperation
	for _, tb := range bitTables {
		ops = append(ops, readOperation{tb.name, tb.function, func(ctx context.Context, c *client.Client, a, q uint16) (int, error) {
			r, err := tb.read(c, ctx, a, q)
			return len(r.Values), err
		}})
	}
	for _, tb := range registerTables {
		ops = append(ops, readOperation{tb.name, tb.function, func(ctx context.Context, c *client.Client, a, q uint16) (int, error) {
			r, err := tb.read(c, ctx, a, q)
			return len(r.Values), err
		}})
	}
	return ops
}

// writeOperation sends one write function code for n items starting at
// address (single-item function codes ignore n). It writes ON and 0x5A5A,
// values that differ from the fixture in the ranges where the tests use it;
// Mask Write Register writes 0x5A5A with And_Mask 0x0000 (APP §6.16), and
// Read/Write Multiple Registers reads the range it writes.
type writeOperation struct {
	name     string
	function modbus.FunctionCode
	multiple bool
	write    func(ctx context.Context, c *client.Client, address uint16, n int) (client.WriteResult, error)
}

var writeOperations = []writeOperation{
	{"write single coil", modbus.WriteSingleCoil, false, func(ctx context.Context, c *client.Client, a uint16, _ int) (client.WriteResult, error) {
		return c.WriteSingleCoil(ctx, a, true)
	}},
	{"write single register", modbus.WriteSingleRegister, false, func(ctx context.Context, c *client.Client, a uint16, _ int) (client.WriteResult, error) {
		return c.WriteSingleRegister(ctx, a, 0x5A5A)
	}},
	{"write multiple coils", modbus.WriteMultipleCoils, true, func(ctx context.Context, c *client.Client, a uint16, n int) (client.WriteResult, error) {
		return c.WriteMultipleCoils(ctx, a, slices.Repeat([]bool{true}, n))
	}},
	{"write multiple registers", modbus.WriteMultipleRegisters, true, func(ctx context.Context, c *client.Client, a uint16, n int) (client.WriteResult, error) {
		return c.WriteMultipleRegisters(ctx, a, slices.Repeat([]uint16{0x5A5A}, n))
	}},
	{"mask write register", modbus.MaskWriteRegister, false, func(ctx context.Context, c *client.Client, a uint16, _ int) (client.WriteResult, error) {
		return c.MaskWriteRegister(ctx, a, 0x0000, 0x5A5A)
	}},
	{"read/write multiple registers", modbus.ReadWriteMultipleRegisters, true, func(ctx context.Context, c *client.Client, a uint16, n int) (client.WriteResult, error) {
		r, err := c.ReadWriteMultipleRegisters(ctx, a, uint16(n), a, slices.Repeat([]uint16{0x5A5A}, n))
		if err != nil && r.Values != nil {
			// Not wrapped: the checks of err must fail.
			return r.WriteResult, fmt.Errorf("values %v returned with error %v", r.Values, err)
		}
		return r.WriteResult, err
	}},
}

// connect returns a client connected to unit of the test server srv, on a
// connection of its own. When the test ends, it checks that the server
// sent no response the client could not match, and closes it.
func (srv testServer) connect(t *testing.T, unit uint8) *client.Client {
	t.Helper()
	address := os.Getenv(srv.addressEnv)
	if address == "" {
		t.Fatalf("%s is not set; run the %s suite with %s (docs/testing.md)", srv.addressEnv, srv.name, srv.script)
	}
	c, err := client.New(client.Config{Address: address, UnitID: unit})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("connect to %s: %v", address, err)
	}
	t.Cleanup(func() {
		if n := c.Status().Discarded; n != 0 {
			t.Errorf("%d responses matched no request", n)
		}
		if err := c.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return c
}

// checkValues reports every value in got, read from s, that differs from
// want(address); the first few are listed.
func checkValues[V comparable](t *testing.T, s span, got []V, want func(int) V) {
	t.Helper()
	const listed = 5
	mismatches := 0
	for i, v := range got {
		a := s.first + i
		if w := want(a); v != w {
			if mismatches++; mismatches <= listed {
				t.Errorf("address %d: got %v, want %v", a, v, w)
			}
		}
	}
	if mismatches > listed {
		t.Errorf("%d of %d values differ in %v", mismatches, len(got), s)
	}
}

func checkNoDeviations(t *testing.T, r client.Result) {
	t.Helper()
	if len(r.Deviations) != 0 {
		t.Errorf("protocol deviations %v, want none", r.Deviations)
	}
}

// checkException fails the test unless err reports that the server
// answered a sent request with function code fc with exception code.
func checkException(t *testing.T, err error, fc modbus.FunctionCode, code modbus.ExceptionCode) {
	t.Helper()
	var te *client.TransactionError
	if !errors.As(err, &te) || !te.Sent {
		t.Fatalf("error %v, want a *client.TransactionError for a sent request", err)
	}
	var ee *modbus.ExceptionError
	if !errors.As(err, &ee) {
		t.Fatalf("error %v, want exception 0x%02X", err, byte(code))
	}
	if ee.Function != fc || ee.Code != code {
		t.Fatalf("exception 0x%02X for function code 0x%02X, want 0x%02X for 0x%02X",
			byte(ee.Code), byte(ee.Function), byte(code), byte(fc))
	}
}

// fields encodes the big-endian 16-bit fields of a write acknowledgement:
// the address, then the value (APP §6.5, §6.6) or the quantity (APP §6.11,
// §6.12), or And_Mask and Or_Mask (APP §6.16).
func fields(address uint16, more ...uint16) []byte {
	b := binary.BigEndian.AppendUint16(nil, address)
	for _, v := range more {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b
}

// checkConfirmed fails the test unless the write was confirmed with exactly
// the acknowledgement want.
func checkConfirmed(t *testing.T, r client.WriteResult, err error, want modbus.PDU) {
	t.Helper()
	if err != nil || r.Outcome != client.OutcomeConfirmed {
		t.Fatalf("outcome %v, error %v; want confirmed", r.Outcome, err)
	}
	if r.PDU.Function != want.Function || !bytes.Equal(r.PDU.Data, want.Data) {
		t.Fatalf("acknowledgement 0x%02X % X, want 0x%02X % X", byte(r.PDU.Function), r.PDU.Data, byte(want.Function), want.Data)
	}
	checkNoDeviations(t, r.Result)
}

// checkWrite writes the n items starting at address twice: first the
// complement of what the server holds, then the original values. Each write
// thus changes every item it targets, so a write that the server
// acknowledges but does not perform fails the test, and the server ends as
// it started. After each write, it checks the acknowledgement against ack
// and reads the target and its neighbours back with read, which the caller
// binds to a connection other than write's: the target must hold the
// written values, the neighbours their previous ones.
func checkWrite[V comparable](t *testing.T, address uint16, n int,
	read func(span) []V, invert func(V) V,
	write func([]V) (client.WriteResult, error), ack func([]V) modbus.PDU,
) {
	t.Helper()
	s := around(address, n)
	before := read(s)
	off := int(address) - s.first
	original := slices.Clone(before[off : off+n])
	changed := make([]V, n)
	for i, v := range original {
		changed[i] = invert(v)
	}
	for _, values := range [][]V{changed, original} {
		r, err := write(values)
		checkConfirmed(t, r, err, ack(values))
		want := slices.Clone(before)
		copy(want[off:], values)
		checkValues(t, s, read(s), func(a int) V { return want[a-s.first] })
	}
}
