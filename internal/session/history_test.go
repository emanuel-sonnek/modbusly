package session

import (
	"bytes"
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// testIdentity is the device identification of the test servers: basic
// and regular objects, one private object and individual access.
var testIdentity = &modbustest.Identity{
	Conformity: 0x83,
	Objects: map[byte]string{
		0x00: "Modbusly test", 0x01: "MBT-1", 0x02: "1.0",
		0x03: "https://example.com", 0x04: "Test server", 0x80: "private",
	},
}

func historyOf(t *testing.T, m *Manager, owner, id string) History {
	t.Helper()
	h, err := m.History(owner, id)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	return h
}

func kinds(h History) []OperationKind {
	var out []OperationKind
	for _, e := range h.Entries {
		out = append(out, e.Kind)
	}
	return out
}

func TestManager_historyRecordsEveryOperation(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	enableWrites(t, m, ownerA, info.ID)
	ctx := t.Context()

	read, err := m.Read(ctx, ownerA, info.ID, ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 4, Quantity: 3})
	if err != nil || read.Err != nil {
		t.Fatalf("Read: %v, %v", err, read.Err)
	}
	failed, err := m.Read(ctx, ownerA, info.ID, ReadRequest{Function: modbus.ReadCoils, Address: 99, Quantity: 2})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	write, err := m.Write(ctx, ownerA, info.ID, WriteRequest{RequestID: "w1", Function: modbus.WriteMultipleRegisters, Address: 10, Registers: []uint16{1, 2}})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	devid, err := m.ReadDeviceIdentification(ctx, ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDBasic})
	if err != nil || devid.Err != nil {
		t.Fatalf("ReadDeviceIdentification: %v, %v", err, devid.Err)
	}
	// A replay sends nothing and adds no entry; a refusal neither.
	if r, err := m.Write(ctx, ownerA, info.ID, WriteRequest{RequestID: "w1", Function: modbus.WriteMultipleRegisters, Address: 10, Registers: []uint16{1, 2}}); err != nil || !r.Replayed || r.HistoryID != write.HistoryID {
		t.Fatalf("replay = %+v, %v; want the recorded write with its history ID", r, err)
	}
	if _, err := m.Read(ctx, ownerA, info.ID, ReadRequest{Function: modbus.ReadCoils, Quantity: 0}); err == nil {
		t.Fatal("invalid read accepted")
	}

	h := historyOf(t, m, ownerA, info.ID)
	if want := []OperationKind{OpConnect, OpRead, OpRead, OpWrite, OpDeviceIdentification}; !slices.Equal(kinds(h), want) {
		t.Fatalf("kinds = %v, want %v", kinds(h), want)
	}
	if h.Trace || h.Size != DefaultLimits.HistorySize || h.Dropped != 0 {
		t.Errorf("history trace %v, size %d, dropped %d; want off, %d, 0", h.Trace, h.Size, h.Dropped, DefaultLimits.HistorySize)
	}
	for i, e := range h.Entries {
		if e.Seq != uint64(i+1) {
			t.Errorf("entry %d has Seq %d, want %d", i, e.Seq, i+1)
		}
		if e.At.IsZero() || e.Duration < 0 {
			t.Errorf("entry %d: At %v, Duration %v", i, e.At, e.Duration)
		}
	}
	if read.HistoryID != 2 || failed.HistoryID != 3 || write.HistoryID != 4 || devid.HistoryID != 5 {
		t.Errorf("history IDs %d, %d, %d, %d; want 2, 3, 4, 5", read.HistoryID, failed.HistoryID, write.HistoryID, devid.HistoryID)
	}

	connect, r, f, w, d := h.Entries[0], h.Entries[1], h.Entries[2], h.Entries[3], h.Entries[4]
	if connect.Err != nil || len(connect.Transactions) != 0 {
		t.Errorf("connect entry = %+v, want success without transactions", connect)
	}
	if r.Function != modbus.ReadHoldingRegisters || r.Address != 4 || r.Quantity != 3 || r.Err != nil || len(r.Transactions) != 1 {
		t.Fatalf("read entry = %+v", r)
	}
	if x := r.Transactions[0]; !x.Sent || x.TransactionID != read.Result.Request.TransactionID || x.UnitID != client.DefaultUnitID ||
		!x.SentAt.Equal(read.Result.SentAt) || !x.ReceivedAt.Equal(read.Result.ReceivedAt) || x.RoundTrip() != read.Result.RoundTrip() {
		t.Errorf("read transaction = %+v, want the client's %+v", x, read.Result)
	}
	var ee *modbus.ExceptionError
	if !errors.As(f.Err, &ee) || ee.Code != modbus.IllegalDataAddress {
		t.Errorf("failed read error = %v, want exception 02", f.Err)
	}
	if w.Function != modbus.WriteMultipleRegisters || w.Address != 10 || w.Quantity != 2 || w.Outcome != client.OutcomeConfirmed {
		t.Errorf("write entry = %+v", w)
	}
	if d.Function != modbus.EncapsulatedInterfaceTransport || d.DeviceIDCode != modbus.ReadDeviceIDBasic || len(d.Transactions) != 1 {
		t.Errorf("device identification entry = %+v", d)
	}
	// Tracing is off: no frame, so no written value, is kept.
	for _, e := range h.Entries {
		for _, x := range e.Transactions {
			if x.Request != nil || x.Response != nil || e.Traced {
				t.Errorf("%v entry keeps frames while tracing is off", e.Kind)
			}
		}
	}
}

func TestManager_traceKeepsTheFramesAsTheyWereOnTheWire(t *testing.T) {
	identity := *testIdentity
	identity.Segment = 21 // five transactions for the extended stream
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: &identity})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	enableWrites(t, m, ownerA, info.ID)
	if info, err := m.SetTrace(ownerA, info.ID, true); err != nil || !info.Trace {
		t.Fatalf("SetTrace: %+v, %v", info, err)
	}
	ctx := t.Context()

	if _, err := m.Read(ctx, ownerA, info.ID, ReadRequest{Function: modbus.ReadCoils, Address: 3, Quantity: 11}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write(ctx, ownerA, info.ID, WriteRequest{RequestID: "w", Function: modbus.WriteSingleCoil, Address: 7, Coils: []bool{true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Read(ctx, ownerA, info.ID, ReadRequest{Function: modbus.ReadInputRegisters, Address: 98, Quantity: 5}); err != nil {
		t.Fatal(err)
	}
	devid, err := m.ReadDeviceIdentification(ctx, ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDExtended})
	if err != nil || devid.Err != nil {
		t.Fatalf("ReadDeviceIdentification: %v, %v", err, devid.Err)
	}

	wire := srv.Exchanges()
	h := historyOf(t, m, ownerA, info.ID)
	var recorded []Exchange
	omitted := 0
	for _, e := range h.Entries[1:] {
		if !e.Traced {
			t.Errorf("%v entry not traced", e.Kind)
		}
		recorded = append(recorded, e.Transactions...)
		omitted += e.Omitted
	}
	// The device identification stream takes more transactions than an
	// entry keeps; the earliest are left out.
	if len(devid.Transactions) <= MaxTracedTransactions || omitted != len(devid.Transactions)-MaxTracedTransactions {
		t.Fatalf("stream of %d transactions, %d omitted; want more than %d with the rest omitted", len(devid.Transactions), omitted, MaxTracedTransactions)
	}
	wire = append(wire[:3], wire[3+omitted:]...)
	if len(recorded) != len(wire) {
		t.Fatalf("history holds %d transactions, the server saw %d", len(recorded), len(wire))
	}
	for i := range wire {
		if !bytes.Equal(recorded[i].Request, wire[i].Request) || !bytes.Equal(recorded[i].Response, wire[i].Response) {
			t.Errorf("transaction %d:\n history request  % x\n server received  % x\n history response % x\n server sent      % x",
				i, recorded[i].Request, wire[i].Request, recorded[i].Response, wire[i].Response)
		}
	}

	// The annotated fields describe the same bytes: the exception response
	// to the input register read carries its code.
	fields := h.Entries[3].Fields()
	if len(fields) != 1 || len(fields[0].Response) == 0 {
		t.Fatalf("fields = %+v", fields)
	}
	last := fields[0].Response[len(fields[0].Response)-1]
	if last.Name != "Exception code" || last.Value != "0x02: Illegal Data Address" {
		t.Errorf("last response field = %+v, want exception code 02", last)
	}

	// Switching tracing off stops recording frames and keeps those already
	// recorded.
	if info, err := m.SetTrace(ownerA, info.ID, false); err != nil || info.Trace {
		t.Fatalf("SetTrace off: %+v, %v", info, err)
	}
	if _, err := m.Read(ctx, ownerA, info.ID, ReadRequest{Function: modbus.ReadHoldingRegisters, Quantity: 1}); err != nil {
		t.Fatal(err)
	}
	h = historyOf(t, m, ownerA, info.ID)
	if e := h.Entries[len(h.Entries)-1]; e.Traced || e.Transactions[0].Request != nil {
		t.Errorf("entry after tracing was switched off keeps frames: %+v", e)
	}
	if e := h.Entries[1]; e.Transactions[0].Request == nil {
		t.Error("frames recorded while tracing was on were dropped")
	}
}

func TestManager_historyIsBounded(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{HistorySize: 3})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	for range 5 {
		if _, err := m.Read(t.Context(), ownerA, info.ID, ReadRequest{Function: modbus.ReadCoils, Quantity: 1}); err != nil {
			t.Fatal(err)
		}
	}
	h := historyOf(t, m, ownerA, info.ID)
	if len(h.Entries) != 3 || h.Entries[0].Seq != 4 || h.Dropped != 3 || h.Size != 3 {
		t.Fatalf("history of %d entries from %d, dropped %d, size %d; want 3 from 4, 3 dropped, size 3", len(h.Entries), h.Entries[0].Seq, h.Dropped, h.Size)
	}
	if _, err := m.HistoryEntry(ownerA, info.ID, 3); !errors.Is(err, ErrEntryNotFound) {
		t.Errorf("dropped entry: %v, want ErrEntryNotFound", err)
	}
	if e, err := m.HistoryEntry(ownerA, info.ID, 5); err != nil || e.Seq != 5 {
		t.Errorf("entry 5 = %+v, %v", e, err)
	}

	if err := m.ClearHistory(ownerA, info.ID); err != nil {
		t.Fatal(err)
	}
	if h := historyOf(t, m, ownerA, info.ID); len(h.Entries) != 0 || h.Dropped != 0 {
		t.Fatalf("after clearing: %+v", h)
	}
	r, err := m.Read(t.Context(), ownerA, info.ID, ReadRequest{Function: modbus.ReadCoils, Quantity: 1})
	if err != nil || r.HistoryID != 7 {
		t.Errorf("read after clearing has history ID %d (%v), want 7: numbers are never reused", r.HistoryID, err)
	}
}

// dropServer accepts connections and closes them when drop is called.
type dropServer struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func newDropServer(t *testing.T) *dropServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &dropServer{ln: ln}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
		s.drop()
	})
	return s
}

// waitAccepted waits until the server has accepted a connection, so that
// drop has one to close: the client's connect can return before the
// server's Accept does.
func (s *dropServer) waitAccepted(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		s.mu.Lock()
		n := len(s.conns)
		s.mu.Unlock()
		if n > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the server accepted no connection")
		}
		time.Sleep(time.Millisecond)
	}
}

func (s *dropServer) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func TestManager_historyRecordsConnectionEvents(t *testing.T) {
	srv := newDropServer(t)
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.ln.Addr().String()))

	srv.waitAccepted(t)
	srv.drop()
	deadline := time.Now().Add(waitTimeout)
	for !slices.Equal(kinds(historyOf(t, m, ownerA, info.ID)), []OperationKind{OpConnect, OpConnectionLost}) {
		if time.Now().After(deadline) {
			t.Fatalf("kinds = %v, want connect and connection lost", kinds(historyOf(t, m, ownerA, info.ID)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	lost := historyOf(t, m, ownerA, info.ID).Entries[1]
	if lost.Err == nil || lost.At.IsZero() {
		t.Errorf("loss entry = %+v, want its cause and time", lost)
	}

	if _, err := m.Reconnect(t.Context(), ownerA, info.ID); err != nil {
		t.Fatal(err)
	}
	// A reconnect that fails is recorded with its error.
	srv.ln.Close()
	if _, err := m.Reconnect(t.Context(), ownerA, info.ID); err != nil {
		t.Fatal(err)
	}
	h := historyOf(t, m, ownerA, info.ID)
	if want := []OperationKind{OpConnect, OpConnectionLost, OpReconnect, OpReconnect}; !slices.Equal(kinds(h), want) {
		t.Fatalf("kinds = %v, want %v; closing for a reconnect is no loss", kinds(h), want)
	}
	if h.Entries[2].Err != nil || h.Entries[3].Err == nil {
		t.Errorf("reconnect errors %v, %v; want success, then the refused attempt", h.Entries[2].Err, h.Entries[3].Err)
	}

	// A read while not connected is an operation that sent nothing.
	r, err := m.Read(t.Context(), ownerA, info.ID, ReadRequest{Function: modbus.ReadCoils, Quantity: 1})
	if err != nil || !errors.Is(r.Err, client.ErrNotConnected) {
		t.Fatalf("read = %v, %v; want not connected", r.Err, err)
	}
	if e, _ := m.HistoryEntry(ownerA, info.ID, r.HistoryID); !errors.Is(e.Err, client.ErrNotConnected) || len(e.Transactions) != 0 {
		t.Errorf("entry of the unsent read = %+v", e)
	}
}

func TestManager_failedConnectionAttemptIsInTheHistory(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	m := newManager(t, Limits{})
	info, err := m.Open(t.Context(), ownerA, settingsFor(t, addr))
	if err != nil {
		t.Fatal(err)
	}
	h := historyOf(t, m, ownerA, info.ID)
	if len(h.Entries) != 1 || h.Entries[0].Kind != OpConnect || h.Entries[0].Err == nil {
		t.Fatalf("history = %+v, want the refused connection attempt", h.Entries)
	}
}

func TestManager_readDeviceIdentification(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	ctx := t.Context()

	t.Run("stream access in read-only mode", func(t *testing.T) {
		res, err := m.ReadDeviceIdentification(ctx, ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDRegular})
		if err != nil || res.Err != nil {
			t.Fatalf("ReadDeviceIdentification: %v, %v", err, res.Err)
		}
		if res.Conformity != 0x83 || len(res.Objects) != 5 || string(res.Objects[0].Value) != "Modbusly test" || res.Objects[4].ID != 0x04 {
			t.Errorf("result = %+v, want conformity 0x83 and objects 0x00–0x04", res)
		}
	})
	t.Run("individual access", func(t *testing.T) {
		res, err := m.ReadDeviceIdentification(ctx, ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDIndividual, ObjectID: 0x80})
		if err != nil || res.Err != nil || len(res.Objects) != 1 || string(res.Objects[0].Value) != "private" || len(res.Transactions) != 1 {
			t.Fatalf("result = %+v, %v", res, err)
		}
	})
	t.Run("unknown object is exception 02", func(t *testing.T) {
		res, err := m.ReadDeviceIdentification(ctx, ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDIndividual, ObjectID: 0x81})
		var ee *modbus.ExceptionError
		if err != nil || !errors.As(res.Err, &ee) || ee.Code != modbus.IllegalDataAddress || res.Objects != nil {
			t.Fatalf("result = %+v, %v; want exception 02", res, err)
		}
	})
	t.Run("invalid requests send nothing", func(t *testing.T) {
		before := srv.Requests()
		for _, tt := range []struct {
			req   DeviceIDRequest
			field string
		}{
			{DeviceIDRequest{Code: 0}, "readDeviceIdCode"},
			{DeviceIDRequest{Code: 5}, "readDeviceIdCode"},
			{DeviceIDRequest{Code: modbus.ReadDeviceIDBasic, ObjectID: 3}, "objectId"},
		} {
			_, err := m.ReadDeviceIdentification(ctx, ownerA, info.ID, tt.req)
			wantValidation(t, err, tt.field)
		}
		if n := srv.Requests(); n != before {
			t.Errorf("server received %d requests, want none", n-before)
		}
	})
}

func TestManager_deviceIdentificationNotSupported(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	res, err := m.ReadDeviceIdentification(t.Context(), ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDBasic})
	var ee *modbus.ExceptionError
	if err != nil || !errors.As(res.Err, &ee) || ee.Code != modbus.IllegalFunction {
		t.Fatalf("result = %+v, %v; want exception 01", res, err)
	}
	if e, _ := m.HistoryEntry(ownerA, info.ID, res.HistoryID); !errors.As(e.Err, &ee) || len(e.Transactions) != 1 {
		t.Errorf("history entry = %+v", e)
	}
}

func TestManager_historyBelongsToItsSession(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	before := srv.Requests()

	calls := map[string]func() error{
		"History":      func() error { _, err := m.History(ownerB, info.ID); return err },
		"HistoryEntry": func() error { _, err := m.HistoryEntry(ownerB, info.ID, 1); return err },
		"ClearHistory": func() error { return m.ClearHistory(ownerB, info.ID) },
		"SetTrace":     func() error { _, err := m.SetTrace(ownerB, info.ID, true); return err },
		"ReadDeviceIdentification": func() error {
			_, err := m.ReadDeviceIdentification(context.Background(), ownerB, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDBasic})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s from another session: %v, want ErrNotFound", name, err)
		}
	}
	if n := srv.Requests(); n != before {
		t.Errorf("server received %d requests, want none", n-before)
	}
	h := historyOf(t, m, ownerA, info.ID)
	if h.Trace || len(h.Entries) != 1 {
		t.Errorf("owner's history changed: %+v", h)
	}
}

func TestManager_deviceIdentificationIsBoundedAsAWhole(t *testing.T) {
	srv := newStallServer(t)
	m := newManager(t, Limits{})
	m.deviceIDTimeout = 50 * time.Millisecond
	info := open(t, m, ownerA, settingsFor(t, srv.ln.Addr().String()))
	start := time.Now()
	res, err := m.ReadDeviceIdentification(t.Context(), ownerA, info.ID, DeviceIDRequest{Code: modbus.ReadDeviceIDBasic})
	if err != nil {
		t.Fatal(err)
	}
	var te *client.TransactionError
	if !errors.As(res.Err, &te) || !te.Sent || !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the sent request ended by the access deadline", res.Err)
	}
	if d := time.Since(start); d >= 2*time.Second {
		t.Errorf("access took %v, want it ended by its 50 ms bound, not the 2 s response timeout", d)
	}
	srv.waitRequest(t)
}
