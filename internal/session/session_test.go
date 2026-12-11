package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

const (
	ownerA = "session-a"
	ownerB = "session-b"
	// waitTimeout bounds every wait for something that happens at once
	// unless the code under test is broken.
	waitTimeout = 5 * time.Second
)

// newManager returns a Manager with the sessions ownerA and ownerB
// started; every connection is closed when the test ends.
func newManager(t *testing.T, limits Limits) *Manager {
	t.Helper()
	m := NewManager(limits, nil)
	m.StartSession(ownerA)
	m.StartSession(ownerB)
	t.Cleanup(m.Shutdown)
	return m
}

// settingsFor returns read-only settings for the server at addr.
func settingsFor(t *testing.T, addr string) Settings {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return Settings{Host: host, Port: uint16(p), UnitID: client.DefaultUnitID, ResponseTimeout: 2 * time.Second}
}

// open opens a connection for owner and fails the test unless it is
// connected.
func open(t *testing.T, m *Manager, owner string, s Settings) Info {
	t.Helper()
	info, err := m.Open(t.Context(), owner, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if info.Status.State != client.StateConnected {
		t.Fatalf("state after Open = %v (%v), want connected", info.Status.State, info.Status.Err)
	}
	return info
}

func enableWrites(t *testing.T, m *Manager, owner, id string) {
	t.Helper()
	if _, err := m.SetWriteMode(owner, id, WritesEnabled); err != nil {
		t.Fatalf("SetWriteMode: %v", err)
	}
}

func wantValidation(t *testing.T, err error, field string) {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v, want a *ValidationError for %q", err, field)
	}
	if ve.Field != field {
		t.Errorf("ValidationError.Field = %q, want %q (%v)", ve.Field, field, ve)
	}
}

// stallServer accepts connections and reads requests but never answers,
// so that transactions stay outstanding until their response timeout.
type stallServer struct {
	ln       net.Listener
	received chan mbap.ADU
}

func newStallServer(t *testing.T) *stallServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &stallServer{ln: ln, received: make(chan mbap.ADU, 16)}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var conns []net.Conn
	wg.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			wg.Go(func() {
				for {
					adu, err := mbap.ReadADU(conn)
					if err != nil {
						return
					}
					s.received <- adu
				}
			})
		}
	})
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return s
}

// waitRequest waits for the next request the stall server receives.
func (s *stallServer) waitRequest(t *testing.T) mbap.ADU {
	t.Helper()
	select {
	case adu := <-s.received:
		return adu
	case <-time.After(waitTimeout):
		t.Fatal("stall server received no request")
	}
	return mbap.ADU{}
}

// expectNoRequest fails the test if the stall server has received a
// request that was not waited for.
func (s *stallServer) expectNoRequest(t *testing.T) {
	t.Helper()
	select {
	case adu := <-s.received:
		t.Fatalf("stall server received an unexpected request: % X", adu.PDU)
	default:
	}
}

func TestManager_connectionLifecycle(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})

	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	if len(info.ID) != 32 {
		t.Errorf("ID = %q, want 32 hexadecimal digits", info.ID)
	}
	if info.WriteMode != ReadOnly {
		t.Errorf("WriteMode = %v, want read-only by default", info.WriteMode)
	}
	if info.Settings.DialTimeout != client.DefaultDialTimeout {
		t.Errorf("DialTimeout = %v, want the client default %v", info.Settings.DialTimeout, client.DefaultDialTimeout)
	}
	srv.WaitOpenConnections(t, 1, waitTimeout)

	list, err := m.List(ownerA)
	if err != nil || len(list) != 1 || list[0].ID != info.ID {
		t.Fatalf("List = %v, %v; want the opened connection", list, err)
	}
	got, err := m.Get(ownerA, info.ID)
	if err != nil || got.Status.State != client.StateConnected {
		t.Fatalf("Get = %+v, %v; want the connected connection", got, err)
	}

	if err := m.Close(ownerA, info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	srv.WaitOpenConnections(t, 0, waitTimeout)
	if _, err := m.Get(ownerA, info.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Close = %v, want ErrNotFound", err)
	}
	if err := m.Close(ownerA, info.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Close = %v, want ErrNotFound", err)
	}
}

func TestManager_failedConnectionAttemptKeepsTheConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens on addr now
	m := newManager(t, Limits{})

	info, err := m.Open(t.Context(), ownerA, settingsFor(t, addr))

	if err != nil {
		t.Fatalf("Open = %v, want the connection created", err)
	}
	if info.Status.State != client.StateDisconnected || info.Status.Err == nil {
		t.Errorf("status = %+v, want disconnected with the cause", info.Status)
	}
	if list, _ := m.List(ownerA); len(list) != 1 {
		t.Errorf("List has %d connections, want the failed one kept for a reconnect", len(list))
	}
}

func TestManager_reconnect(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))

	got, err := m.Reconnect(t.Context(), ownerA, info.ID)

	if err != nil || got.Status.State != client.StateConnected {
		t.Fatalf("Reconnect = %+v, %v; want connected", got.Status, err)
	}
	srv.WaitOpenConnections(t, 1, waitTimeout)
	res, err := m.Read(t.Context(), ownerA, info.ID, ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 0, Quantity: 1})
	if err != nil || res.Err != nil {
		t.Errorf("read after reconnect = %v, %v; want values", err, res.Err)
	}
}

func TestManager_sessionsCannotUseEachOthersConnections(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	enableWrites(t, m, ownerA, info.ID)
	ctx := t.Context()

	operations := map[string]func() error{
		"Get": func() error { _, err := m.Get(ownerB, info.ID); return err },
		"SetWriteMode": func() error {
			_, err := m.SetWriteMode(ownerB, info.ID, ReadOnly)
			return err
		},
		"Reconnect": func() error { _, err := m.Reconnect(ctx, ownerB, info.ID); return err },
		"Read": func() error {
			_, err := m.Read(ctx, ownerB, info.ID, ReadRequest{Function: modbus.ReadCoils, Address: 0, Quantity: 1})
			return err
		},
		"Write": func() error {
			_, err := m.Write(ctx, ownerB, info.ID, WriteRequest{RequestID: "w1", Function: modbus.WriteSingleCoil, Coils: []bool{true}})
			return err
		},
		"Journal": func() error { _, err := m.Journal(ownerB, info.ID); return err },
		"Close":   func() error { return m.Close(ownerB, info.ID) },
	}
	for name, op := range operations {
		t.Run(name+" by another session finds no connection", func(t *testing.T) {
			if err := op(); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s = %v, want ErrNotFound", name, err)
			}
		})
	}

	if list, err := m.List(ownerB); err != nil || len(list) != 0 {
		t.Errorf("List of the other session = %v, %v; want empty", list, err)
	}
	if srv.Requests() != 0 {
		t.Errorf("server received %d requests, want 0", srv.Requests())
	}
	got, err := m.Get(ownerA, info.ID)
	if err != nil || got.Status.State != client.StateConnected || got.WriteMode != WritesEnabled {
		t.Errorf("owner's connection = %+v, %v; want it untouched", got, err)
	}
}

func TestManager_endedSessionsAndShutdown(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	s := settingsFor(t, srv.Addr())
	a1 := open(t, m, ownerA, s)
	open(t, m, ownerA, s)
	open(t, m, ownerB, s)
	srv.WaitOpenConnections(t, 3, waitTimeout)

	t.Run("a session that was never started has no connections", func(t *testing.T) {
		if _, err := m.Open(t.Context(), "unknown", s); !errors.Is(err, ErrSessionEnded) {
			t.Errorf("Open = %v, want ErrSessionEnded", err)
		}
		if _, err := m.List("unknown"); !errors.Is(err, ErrSessionEnded) {
			t.Errorf("List = %v, want ErrSessionEnded", err)
		}
	})

	t.Run("ending a session closes only its connections", func(t *testing.T) {
		m.EndSession(ownerA)

		srv.WaitOpenConnections(t, 1, waitTimeout)
		if _, err := m.Get(ownerA, a1.ID); !errors.Is(err, ErrSessionEnded) {
			t.Errorf("Get after EndSession = %v, want ErrSessionEnded", err)
		}
		if list, _ := m.List(ownerB); len(list) != 1 {
			t.Errorf("other session has %d connections, want 1", len(list))
		}
	})

	t.Run("shutdown closes every connection and refuses new ones", func(t *testing.T) {
		m.Shutdown()

		srv.WaitOpenConnections(t, 0, waitTimeout)
		if _, err := m.List(ownerB); !errors.Is(err, ErrShutdown) {
			t.Errorf("List after Shutdown = %v, want ErrShutdown", err)
		}
		m.StartSession("late")
		if _, err := m.Open(t.Context(), "late", s); !errors.Is(err, ErrShutdown) {
			t.Errorf("Open after Shutdown = %v, want ErrShutdown", err)
		}
	})
}

func TestManager_connectionLimit(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{MaxConnections: 2})
	s := settingsFor(t, srv.Addr())
	first := open(t, m, ownerA, s)
	open(t, m, ownerA, s)

	if _, err := m.Open(t.Context(), ownerA, s); !errors.Is(err, ErrConnectionLimit) {
		t.Fatalf("third Open = %v, want ErrConnectionLimit", err)
	}
	open(t, m, ownerB, s) // the limit is per session

	if err := m.Close(ownerA, first.ID); err != nil {
		t.Fatal(err)
	}
	open(t, m, ownerA, s)
}

func TestManager_openValidatesSettings(t *testing.T) {
	m := newManager(t, Limits{})
	valid := Settings{Host: "192.0.2.1", Port: 502, UnitID: 1}
	tests := []struct {
		name   string
		change func(*Settings)
		field  string
	}{
		{"empty host", func(s *Settings) { s.Host = "" }, "host"},
		{"host with a port", func(s *Settings) { s.Host = "192.0.2.1:502" }, "host"},
		{"host that is no name", func(s *Settings) { s.Host = "bad host" }, "host"},
		{"port 0", func(s *Settings) { s.Port = 0 }, "port"},
		{"connect timeout below 100 ms", func(s *Settings) { s.DialTimeout = 50 * time.Millisecond }, "connectTimeoutMs"},
		{"response timeout above 60 s", func(s *Settings) { s.ResponseTimeout = 61 * time.Second }, "responseTimeoutMs"},
		{"unknown write mode", func(s *Settings) { s.WriteMode = 7 }, "writeMode"},
		{"name of 65 characters", func(s *Settings) { s.Name = strings.Repeat("n", 65) }, "name"},
		{"name with a line break", func(s *Settings) { s.Name = "a\nb" }, "name"},
		{"name with a bidirectional override", func(s *Settings) { s.Name = "a\u202eb" }, "name"},
		{"name with white space around it", func(s *Settings) { s.Name = " meter" }, "name"},
		{"name that is not UTF-8", func(s *Settings) { s.Name = "\xff" }, "name"},
		{"device reference that is no ID", func(s *Settings) { s.DeviceID = "../device" }, "deviceId"},
		{"device reference in capitals", func(s *Settings) { s.DeviceID = strings.Repeat("A", 32) }, "deviceId"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid
			tt.change(&s)
			_, err := m.Open(t.Context(), ownerA, s)
			wantValidation(t, err, tt.field)
		})
	}
	if list, _ := m.List(ownerA); len(list) != 0 {
		t.Errorf("List has %d connections, want none created by invalid settings", len(list))
	}
}

func TestManager_read(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	ctx := t.Context()

	t.Run("every read function code returns the server's values", func(t *testing.T) {
		tests := []struct {
			fc   modbus.FunctionCode
			bits func(int) bool
			regs func(int) uint16
		}{
			{modbus.ReadCoils, modbustest.CoilAt, nil},
			{modbus.ReadDiscreteInputs, modbustest.DiscreteInputAt, nil},
			{modbus.ReadHoldingRegisters, nil, modbustest.HoldingRegisterAt},
			{modbus.ReadInputRegisters, nil, modbustest.InputRegisterAt},
		}
		for _, tt := range tests {
			res, err := m.Read(ctx, ownerA, id, ReadRequest{Function: tt.fc, Address: 10, Quantity: 5})
			if err != nil || res.Err != nil {
				t.Fatalf("FC 0x%02X: Read = %v, %v", byte(tt.fc), err, res.Err)
			}
			for i := range 5 {
				switch {
				case tt.bits != nil && res.Bits[i] != tt.bits(10+i):
					t.Errorf("FC 0x%02X: bit %d = %v, want %v", byte(tt.fc), 10+i, res.Bits[i], tt.bits(10+i))
				case tt.regs != nil && res.Registers[i] != tt.regs(10+i):
					t.Errorf("FC 0x%02X: register %d = %d, want %d", byte(tt.fc), 10+i, res.Registers[i], tt.regs(10+i))
				}
			}
			if res.Result.SentAt.IsZero() || len(res.Result.Response.PDU) == 0 {
				t.Errorf("FC 0x%02X: transaction %+v, want request and response", byte(tt.fc), res.Result)
			}
		}
	})

	t.Run("an exception response is a result, not an error", func(t *testing.T) {
		res, err := m.Read(ctx, ownerA, id, ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 99, Quantity: 2})
		if err != nil {
			t.Fatalf("Read = %v, want the exception in the result", err)
		}
		var ee *modbus.ExceptionError
		if !errors.As(res.Err, &ee) || ee.Code != modbus.IllegalDataAddress {
			t.Errorf("result error = %v, want exception 02", res.Err)
		}
		if res.Registers != nil {
			t.Errorf("Registers = %v, want none", res.Registers)
		}
	})

	t.Run("invalid reads are refused before sending", func(t *testing.T) {
		before := srv.Requests()
		tests := []struct {
			name  string
			req   ReadRequest
			field string
		}{
			{"write function code", ReadRequest{Function: modbus.WriteSingleCoil, Address: 0, Quantity: 1}, "functionCode"},
			{"quantity 0", ReadRequest{Function: modbus.ReadCoils, Address: 0, Quantity: 0}, "quantity"},
			{"2001 coils", ReadRequest{Function: modbus.ReadCoils, Address: 0, Quantity: 2001}, "quantity"},
			{"126 registers", ReadRequest{Function: modbus.ReadInputRegisters, Address: 0, Quantity: 126}, "quantity"},
			{"range beyond address 65535", ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 65535, Quantity: 2}, "address"},
		}
		for _, tt := range tests {
			_, err := m.Read(ctx, ownerA, id, tt.req)
			wantValidation(t, err, tt.field)
		}
		if got := srv.Requests(); got != before {
			t.Errorf("server received %d more requests, want 0", got-before)
		}
	})
}

func TestManager_writeModeReadOnlyRefusesWithoutSending(t *testing.T) {
	// W4 (compliance §2.2): the backend refuses the write while the
	// connection is read-only and sends nothing.
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID

	for _, req := range []WriteRequest{
		{RequestID: "a", Function: modbus.WriteSingleCoil, Address: 1, Coils: []bool{true}},
		{RequestID: "b", Function: modbus.WriteSingleRegister, Address: 1, Registers: []uint16{7}},
		{RequestID: "c", Function: modbus.WriteMultipleCoils, Address: 1, Coils: []bool{true, false}},
		{RequestID: "d", Function: modbus.WriteMultipleRegisters, Address: 1, Registers: []uint16{7, 8}},
	} {
		if _, err := m.Write(t.Context(), ownerA, id, req); !errors.Is(err, ErrReadOnly) {
			t.Errorf("FC 0x%02X: Write = %v, want ErrReadOnly", byte(req.Function), err)
		}
	}

	if srv.Requests() != 0 {
		t.Errorf("server received %d requests, want 0", srv.Requests())
	}
	if j, _ := m.Journal(ownerA, id); len(j) != 0 {
		t.Errorf("journal = %v, want empty: refusals are not write attempts", j)
	}

	// Disabling writes again takes effect for the next write.
	enableWrites(t, m, ownerA, id)
	if _, err := m.SetWriteMode(ownerA, id, ReadOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write(t.Context(), ownerA, id, WriteRequest{RequestID: "e", Function: modbus.WriteSingleCoil, Coils: []bool{true}}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("Write after disabling writes = %v, want ErrReadOnly", err)
	}
}

func TestManager_writeEveryFunctionCode(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	enableWrites(t, m, ownerA, id)

	tests := []struct {
		req   WriteRequest
		check func() bool
	}{
		{WriteRequest{RequestID: "fc05", Function: modbus.WriteSingleCoil, Address: 1, Coils: []bool{true}},
			func() bool { return srv.Coil(1) }},
		{WriteRequest{RequestID: "fc06", Function: modbus.WriteSingleRegister, Address: 2, Registers: []uint16{0x1234}},
			func() bool { return srv.HoldingRegister(2) == 0x1234 }},
		{WriteRequest{RequestID: "fc0f", Function: modbus.WriteMultipleCoils, Address: 3, Coils: []bool{false, true}},
			func() bool { return !srv.Coil(3) && srv.Coil(4) }},
		{WriteRequest{RequestID: "fc10", Function: modbus.WriteMultipleRegisters, Address: 5, Registers: []uint16{1, 2, 3}},
			func() bool {
				return srv.HoldingRegister(5) == 1 && srv.HoldingRegister(6) == 2 && srv.HoldingRegister(7) == 3
			}},
	}
	for _, tt := range tests {
		res, err := m.Write(t.Context(), ownerA, id, tt.req)
		if err != nil {
			t.Fatalf("FC 0x%02X: Write = %v", byte(tt.req.Function), err)
		}
		if res.Outcome != client.OutcomeConfirmed || res.Err != nil || res.Replayed {
			t.Errorf("FC 0x%02X: outcome %v, error %v, replayed %v; want confirmed", byte(tt.req.Function), res.Outcome, res.Err, res.Replayed)
		}
		if !tt.check() {
			t.Errorf("FC 0x%02X: the server does not hold the written values", byte(tt.req.Function))
		}
	}

	if got := srv.Requests(); got != int64(len(tests)) {
		t.Errorf("server received %d requests, want %d: one per write", got, len(tests))
	}
	j, err := m.Journal(ownerA, id)
	if err != nil || len(j) != len(tests) {
		t.Fatalf("journal = %d entries, %v; want %d", len(j), err, len(tests))
	}
	for i, e := range j {
		if e.Request.RequestID != tests[i].req.RequestID || e.Outcome != client.OutcomeConfirmed || e.At.IsZero() {
			t.Errorf("journal[%d] = %+v, want the confirmed write %q", i, e, tests[i].req.RequestID)
		}
	}
}

func TestManager_writeOutcomesAreRecorded(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100, Failing: []byte{0x06}})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	enableWrites(t, m, ownerA, id)
	ctx := t.Context()

	rejected, err := m.Write(ctx, ownerA, id, WriteRequest{RequestID: "r", Function: modbus.WriteMultipleRegisters, Address: 99, Registers: []uint16{1, 2}})
	if err != nil || rejected.Outcome != client.OutcomeRejected {
		t.Errorf("write beyond the table: outcome %v, error %v; want rejected (exception 02)", rejected.Outcome, err)
	}
	unknown, err := m.Write(ctx, ownerA, id, WriteRequest{RequestID: "u", Function: modbus.WriteSingleRegister, Address: 1, Registers: []uint16{1}})
	if err != nil || unknown.Outcome != client.OutcomeUnknown {
		t.Errorf("write failing in the server: outcome %v, error %v; want unknown (exception 04)", unknown.Outcome, err)
	}

	j, _ := m.Journal(ownerA, id)
	if len(j) != 2 || j[0].Outcome != client.OutcomeRejected || j[1].Outcome != client.OutcomeUnknown {
		t.Errorf("journal = %+v, want the rejected and the unknown write", j)
	}
	var ee *modbus.ExceptionError
	if !errors.As(j[1].Err, &ee) || ee.Code != modbus.ServerDeviceFailure {
		t.Errorf("journal error = %v, want exception 04", j[1].Err)
	}
}

func TestManager_duplicateRequestIDReturnsRecordedOutcome(t *testing.T) {
	// W5 (compliance §2.2): a duplicate submission returns the recorded
	// outcome and sends nothing.
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	enableWrites(t, m, ownerA, id)
	req := WriteRequest{RequestID: "once", Function: modbus.WriteMultipleRegisters, Address: 3, Registers: []uint16{10, 20}}

	first, err := m.Write(t.Context(), ownerA, id, req)
	if err != nil || first.Outcome != client.OutcomeConfirmed {
		t.Fatalf("first Write = %v, %v", first.Outcome, err)
	}
	// The device changes the register; a resent write would undo that.
	if _, err := m.Write(t.Context(), ownerA, id, WriteRequest{RequestID: "other", Function: modbus.WriteSingleRegister, Address: 3, Registers: []uint16{99}}); err != nil {
		t.Fatal(err)
	}

	t.Run("the same write returns the recorded outcome", func(t *testing.T) {
		again, err := m.Write(t.Context(), ownerA, id, req)
		if err != nil {
			t.Fatalf("repeated Write = %v", err)
		}
		if !again.Replayed || again.Outcome != first.Outcome || !again.At.Equal(first.At) ||
			again.Result.Request.TransactionID != first.Result.Request.TransactionID {
			t.Errorf("repeated Write = %+v, want the recorded result of the first", again)
		}
	})

	t.Run("also after the connection became read-only", func(t *testing.T) {
		if _, err := m.SetWriteMode(ownerA, id, ReadOnly); err != nil {
			t.Fatal(err)
		}
		again, err := m.Write(t.Context(), ownerA, id, req)
		if err != nil || !again.Replayed {
			t.Errorf("repeated Write = %+v, %v; want the recorded result", again, err)
		}
		enableWrites(t, m, ownerA, id)
	})

	t.Run("a different write with the same identifier is refused", func(t *testing.T) {
		other := req
		other.Registers = []uint16{10, 21}
		if _, err := m.Write(t.Context(), ownerA, id, other); !errors.Is(err, ErrRequestIDReused) {
			t.Errorf("Write = %v, want ErrRequestIDReused", err)
		}
	})

	if got := srv.Requests(); got != 2 {
		t.Errorf("server received %d requests, want 2: each identifier sent once", got)
	}
	if got := srv.HoldingRegister(3); got != 99 {
		t.Errorf("register 3 = %d, want 99: the duplicate must not be resent", got)
	}
	if j, _ := m.Journal(ownerA, id); len(j) != 2 {
		t.Errorf("journal has %d entries, want 2: replays are not new attempts", len(j))
	}
}

func TestManager_duplicateOfARunningWriteIsRefused(t *testing.T) {
	stall := newStallServer(t)
	m := newManager(t, Limits{})
	s := settingsFor(t, stall.ln.Addr().String())
	s.ResponseTimeout = client.MaxTimeout
	id := open(t, m, ownerA, s).ID
	enableWrites(t, m, ownerA, id)
	req := WriteRequest{RequestID: "slow", Function: modbus.WriteSingleCoil, Address: 0, Coils: []bool{true}}

	done := make(chan WriteResult, 1)
	go func() {
		res, _ := m.Write(context.Background(), ownerA, id, req)
		done <- res
	}()
	stall.waitRequest(t)

	if _, err := m.Write(t.Context(), ownerA, id, req); !errors.Is(err, ErrWriteInProgress) {
		t.Errorf("duplicate while running = %v, want ErrWriteInProgress", err)
	}
	stall.expectNoRequest(t)

	// Closing the connection ends the outstanding write; it was sent, so
	// its outcome is unknown.
	if err := m.Close(ownerA, id); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if res.Outcome != client.OutcomeUnknown {
			t.Errorf("outcome of the write cut off by Close = %v, want unknown", res.Outcome)
		}
	case <-time.After(waitTimeout):
		t.Fatal("write did not end after Close")
	}
}

func TestManager_contextCancellation(t *testing.T) {
	t.Run("a write whose context has ended is not sent", func(t *testing.T) {
		srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
		m := newManager(t, Limits{})
		id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
		enableWrites(t, m, ownerA, id)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		res, err := m.Write(ctx, ownerA, id, WriteRequest{RequestID: "c", Function: modbus.WriteSingleCoil, Coils: []bool{true}})

		if err != nil || res.Outcome != client.OutcomeNotSent || !errors.Is(res.Err, context.Canceled) {
			t.Errorf("Write = %v, %v (%v); want not sent because of the context", res.Outcome, err, res.Err)
		}
		if srv.Requests() != 0 {
			t.Errorf("server received %d requests, want 0", srv.Requests())
		}
		if j, _ := m.Journal(ownerA, id); len(j) != 1 || j[0].Outcome != client.OutcomeNotSent {
			t.Errorf("journal = %+v, want the attempt recorded as not sent", j)
		}
	})

	t.Run("a queued read whose context ends is never sent", func(t *testing.T) {
		stall := newStallServer(t)
		m := newManager(t, Limits{})
		s := settingsFor(t, stall.ln.Addr().String())
		s.ResponseTimeout = client.MaxTimeout
		id := open(t, m, ownerA, s).ID
		req := ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 0, Quantity: 1}

		first := make(chan ReadResult, 1)
		go func() {
			res, _ := m.Read(context.Background(), ownerA, id, req)
			first <- res
		}()
		stall.waitRequest(t) // the first read now holds the connection

		ctx, cancel := context.WithCancel(t.Context())
		second := make(chan ReadResult, 1)
		go func() {
			res, _ := m.Read(ctx, ownerA, id, req)
			second <- res
		}()
		cancel()

		select {
		case res := <-second:
			var te *client.TransactionError
			if !errors.As(res.Err, &te) || te.Sent || !errors.Is(res.Err, context.Canceled) {
				t.Errorf("queued read error = %v, want not sent because of the context", res.Err)
			}
		case <-time.After(waitTimeout):
			t.Fatal("cancelled read did not return")
		}
		stall.expectNoRequest(t)
		if err := m.Close(ownerA, id); err != nil {
			t.Fatal(err)
		}
		<-first
	})
}

func TestManager_journalIsBounded(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{JournalSize: 2})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	enableWrites(t, m, ownerA, id)

	for i := range 3 {
		req := WriteRequest{RequestID: fmt.Sprintf("w%d", i), Function: modbus.WriteSingleRegister, Address: uint16(i), Registers: []uint16{uint16(i)}}
		if _, err := m.Write(t.Context(), ownerA, id, req); err != nil {
			t.Fatal(err)
		}
	}

	j, _ := m.Journal(ownerA, id)
	ids := []string{}
	for _, e := range j {
		ids = append(ids, e.Request.RequestID)
	}
	if !slices.Equal(ids, []string{"w1", "w2"}) {
		t.Errorf("journal holds %v, want the newest two [w1 w2]", ids)
	}
	// The record of an identifier ends with its journal entry.
	c, _ := m.lookup(ownerA, id)
	c.mu.Lock()
	_, kept := c.writes["w0"]
	n := len(c.writes)
	c.mu.Unlock()
	if kept || n != 2 {
		t.Errorf("request identifiers kept: w0 %v, %d in total; want only those in the journal", kept, n)
	}
}

func TestManager_writeValidation(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	enableWrites(t, m, ownerA, id)
	tests := []struct {
		name  string
		req   WriteRequest
		field string
	}{
		{"missing request identifier", WriteRequest{Function: modbus.WriteSingleCoil, Coils: []bool{true}}, "requestId"},
		{"request identifier with a space", WriteRequest{RequestID: "a b", Function: modbus.WriteSingleCoil, Coils: []bool{true}}, "requestId"},
		{"request identifier of 65 characters", WriteRequest{RequestID: string(make([]byte, 65)), Function: modbus.WriteSingleCoil, Coils: []bool{true}}, "requestId"},
		{"read function code", WriteRequest{RequestID: "x", Function: modbus.ReadCoils, Coils: []bool{true}}, "functionCode"},
		{"Mask Write Register is not offered here", WriteRequest{RequestID: "x", Function: 0x16, Registers: []uint16{1}}, "functionCode"},
		{"registers for a coil write", WriteRequest{RequestID: "x", Function: modbus.WriteSingleCoil, Registers: []uint16{1}}, "registers"},
		{"coils for a register write", WriteRequest{RequestID: "x", Function: modbus.WriteMultipleRegisters, Coils: []bool{true}}, "coils"},
		{"no values", WriteRequest{RequestID: "x", Function: modbus.WriteMultipleCoils}, "coils"},
		{"two values for Write Single Register", WriteRequest{RequestID: "x", Function: modbus.WriteSingleRegister, Registers: []uint16{1, 2}}, "registers"},
		{"124 registers", WriteRequest{RequestID: "x", Function: modbus.WriteMultipleRegisters, Registers: make([]uint16, 124)}, "registers"},
		{"1969 coils", WriteRequest{RequestID: "x", Function: modbus.WriteMultipleCoils, Coils: make([]bool, 1969)}, "coils"},
		{"range beyond address 65535", WriteRequest{RequestID: "x", Function: modbus.WriteMultipleRegisters, Address: 65535, Registers: []uint16{1, 2}}, "address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := m.Write(t.Context(), ownerA, id, tt.req)
			wantValidation(t, err, tt.field)
		})
	}
	if srv.Requests() != 0 {
		t.Errorf("server received %d requests, want 0", srv.Requests())
	}
}

func TestManager_concurrentUse(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 100})
	m := newManager(t, Limits{})
	s := settingsFor(t, srv.Addr())
	id := open(t, m, ownerA, s).ID
	enableWrites(t, m, ownerA, id)

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			req := WriteRequest{RequestID: fmt.Sprintf("c%d", i), Function: modbus.WriteSingleRegister, Address: uint16(i), Registers: []uint16{uint16(i)}}
			if res, err := m.Write(t.Context(), ownerA, id, req); err != nil || res.Outcome != client.OutcomeConfirmed {
				t.Errorf("write %d = %v, %v", i, res.Outcome, err)
			}
		})
		wg.Go(func() {
			if res, err := m.Read(t.Context(), ownerA, id, ReadRequest{Function: modbus.ReadCoils, Address: 0, Quantity: 8}); err != nil || res.Err != nil {
				t.Errorf("read %d = %v, %v", i, err, res.Err)
			}
		})
		wg.Go(func() {
			if _, err := m.List(ownerA); err != nil {
				t.Errorf("List = %v", err)
			}
		})
	}
	wg.Go(func() {
		if _, err := m.Open(t.Context(), ownerB, s); err != nil {
			t.Errorf("Open = %v", err)
		}
	})
	wg.Wait()

	if j, _ := m.Journal(ownerA, id); len(j) != 8 {
		t.Errorf("journal has %d entries, want 8", len(j))
	}
}

func TestManager_connectionAttemptThatOutlivesItsOwnerIsClosed(t *testing.T) {
	// EndSession can run between Open registering a connection and its
	// connection attempt; its Close then finds nothing to close. Simulate
	// that order: the session ends, then the attempt completes.
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	id := open(t, m, ownerA, settingsFor(t, srv.Addr())).ID
	c, err := m.lookup(ownerA, id)
	if err != nil {
		t.Fatal(err)
	}
	srv.WaitOpenConnections(t, 1, waitTimeout)

	m.mu.Lock()
	delete(m.sessions, ownerA) // EndSession without its Close
	m.mu.Unlock()

	if err := m.stillOwned(ownerA, c); !errors.Is(err, ErrSessionEnded) {
		t.Errorf("stillOwned = %v, want ErrSessionEnded", err)
	}
	srv.WaitOpenConnections(t, 0, waitTimeout)

	m.StartSession(ownerB)
	other := open(t, m, ownerB, settingsFor(t, srv.Addr()))
	oc, _ := m.lookup(ownerB, other.ID)
	if err := m.Close(ownerB, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.stillOwned(ownerB, oc); !errors.Is(err, ErrNotFound) {
		t.Errorf("stillOwned after Close = %v, want ErrNotFound", err)
	}
}
