package session

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

func readHolding(t *testing.T, m *Manager, owner, id string) ReadResult {
	t.Helper()
	r, err := m.Read(context.Background(), owner, id, ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 0, Quantity: 1})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return r
}

// lastUnitID returns the unit identifier of the last request srv
// received: byte 6 of the MBAP header (TCP §3.1.3).
func lastUnitID(t *testing.T, srv *modbustest.Server) byte {
	t.Helper()
	ex := srv.Exchanges()
	if len(ex) == 0 || len(ex[len(ex)-1].Request) < 7 {
		t.Fatal("the server received no request")
	}
	return ex[len(ex)-1].Request[6]
}

func TestManager_UpdateSettings_unitIdentifier(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	enableWrites(t, m, ownerA, info.ID)
	readHolding(t, m, ownerA, info.ID)
	before := len(historyOf(t, m, ownerA, info.ID).Entries)

	s := info.Settings
	s.UnitID = 7
	got, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s)
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if got.ID != info.ID || got.Settings.UnitID != 7 || got.Status.State != client.StateConnected {
		t.Errorf("after UpdateSettings = %+v; want the same connection with unit 7, connected", got)
	}
	// A changed endpoint returns the write mode to read-only (ADR 0003).
	if got.WriteMode != ReadOnly {
		t.Errorf("write mode = %v, want read-only after the unit identifier changed", got.WriteMode)
	}
	readHolding(t, m, ownerA, info.ID)
	if u := lastUnitID(t, srv); u != 7 {
		t.Errorf("next request has unit identifier %d, want 7 (TCP §4.4.1.2)", u)
	}

	h := historyOf(t, m, ownerA, info.ID)
	if len(h.Entries) != before+2 {
		t.Fatalf("history has %d entries, want the earlier %d kept plus the change and a read", len(h.Entries), before)
	}
	change := h.Entries[before]
	want := SettingsChange{
		From:           Endpoint{Host: info.Settings.Host, Port: info.Settings.Port, UnitID: info.Settings.UnitID},
		To:             Endpoint{Host: info.Settings.Host, Port: info.Settings.Port, UnitID: 7},
		WriteModeReset: true,
	}
	if change.Kind != OpSettingsChanged || change.Change == nil || *change.Change != want || change.Err != nil {
		t.Errorf("change entry = %+v (%+v), want %+v", change, change.Change, want)
	}
}

func TestManager_UpdateSettings_keepsTheWriteModeForTheSameEndpoint(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	enableWrites(t, m, ownerA, info.ID)

	s := info.Settings
	s.ResponseTimeout = 4 * time.Second
	got, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s)
	if err != nil || got.WriteMode != WritesEnabled || got.Settings.ResponseTimeout != 4*time.Second {
		t.Fatalf("UpdateSettings of a timeout = %+v, %v; want writes still enabled and the new timeout", got, err)
	}
	h := historyOf(t, m, ownerA, info.ID)
	if last := h.Entries[len(h.Entries)-1]; last.Kind != OpSettingsChanged || last.Change.WriteModeReset {
		t.Errorf("last entry = %+v, want a settings change without a write mode reset", last)
	}
}

func TestManager_UpdateSettings_nameOnly(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	enableWrites(t, m, ownerA, info.ID)
	before := historyOf(t, m, ownerA, info.ID).Entries

	s := info.Settings
	s.Name = "Pump station"
	got, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s)
	if err != nil || got.Settings.Name != "Pump station" || got.WriteMode != WritesEnabled {
		t.Fatalf("UpdateSettings of the name = %+v, %v; want the name and writes still enabled", got, err)
	}
	if after := historyOf(t, m, ownerA, info.ID).Entries; len(after) != len(before) {
		t.Errorf("history has %d entries, want %d: renaming does not reconnect", len(after), len(before))
	}
	srv.WaitOpenConnections(t, 1, waitTimeout)
}

func TestManager_UpdateSettings_invalidSettingsChangeNothing(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	for field, change := range map[string]func(s *Settings){
		"host": func(s *Settings) { s.Host = "plc 1" },
		"port": func(s *Settings) { s.Port = 0 },
		"name": func(s *Settings) { s.Name = "a\nb" },
	} {
		s := info.Settings
		change(&s)
		_, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s)
		wantValidation(t, err, field)
	}
	got, _ := m.Get(ownerA, info.ID)
	if got.Settings != info.Settings || got.Status.State != client.StateConnected {
		t.Errorf("after refused changes = %+v, want the connection unchanged", got)
	}
}

func TestManager_UpdateSettings_unknownOrClosedConnection(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	if _, err := m.UpdateSettings(context.Background(), ownerB, info.ID, info.Settings); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateSettings from another session = %v, want ErrNotFound", err)
	}
	if err := m.Close(ownerA, info.ID); err != nil {
		t.Fatal(err)
	}
	s := info.Settings
	s.UnitID = 9
	if _, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateSettings after Close = %v, want ErrNotFound", err)
	}
	srv.WaitOpenConnections(t, 0, waitTimeout)
}

// TestManager_UpdateSettings_sendsNothingQueuedAgain checks that a read
// outstanding on the old connection and one waiting behind it end with
// the change, and that neither reaches the new server (ADR 0003).
func TestManager_UpdateSettings_sendsNothingQueuedAgain(t *testing.T) {
	stall := newStallServer(t)
	next := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	s := settingsFor(t, stall.ln.Addr().String())
	s.ResponseTimeout = 30 * time.Second
	info := open(t, m, ownerA, s)

	var wg sync.WaitGroup
	results := make([]ReadResult, 2)
	for i := range results {
		wg.Go(func() {
			results[i], _ = m.Read(context.Background(), ownerA, info.ID, ReadRequest{Function: modbus.ReadHoldingRegisters, Address: uint16(i), Quantity: 1})
		})
	}
	stall.waitRequest(t)

	moved := settingsFor(t, next.Addr())
	moved.ResponseTimeout = s.ResponseTimeout
	if _, err := m.UpdateSettings(context.Background(), ownerA, info.ID, moved); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	wg.Wait()
	for i, r := range results {
		if r.Err == nil {
			t.Errorf("read %d = %+v, want it ended by the change", i, r)
		}
	}
	if n := next.Requests(); n != 0 {
		t.Errorf("the new server received %d requests, want 0", n)
	}
	stall.expectNoRequest(t)
}

// TestManager_UpdateSettings_writesNeverReachTheNewEndpoint sends writes
// while the connection moves to another server: each goes to the server
// it was allowed for or is refused, never to the new one (ADR 0003).
func TestManager_UpdateSettings_writesNeverReachTheNewEndpoint(t *testing.T) {
	old := modbustest.NewServer(t, modbustest.Config{Size: 10})
	next := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, old.Addr()))
	enableWrites(t, m, ownerA, info.ID)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var sequence atomic.Int64
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				id := "w" + strconv.FormatInt(sequence.Add(1), 10)
				_, err := m.Write(context.Background(), ownerA, info.ID, WriteRequest{RequestID: id, Function: modbus.WriteSingleRegister, Address: 1, Registers: []uint16{42}})
				if errors.Is(err, ErrReadOnly) {
					return
				}
			}
		})
	}
	moved := settingsFor(t, next.Addr())
	got, err := m.UpdateSettings(context.Background(), ownerA, info.ID, moved)
	close(stop)
	wg.Wait()
	if err != nil || got.WriteMode != ReadOnly {
		t.Fatalf("UpdateSettings = %+v, %v; want read-only", got, err)
	}
	if n := next.Requests(); n != 0 {
		t.Errorf("the new server received %d requests, want 0: writes were allowed for the old one only", n)
	}
}

func TestManager_SetReads(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	if info.Reads == nil || len(info.Reads) != 0 {
		t.Fatalf("a new connection has reads %#v, want an empty list", info.Reads)
	}

	reads := []device.Read{{Label: " Device name ", Table: device.HoldingRegisters, Address: 52, Quantity: 10}}
	got, err := m.SetReads(ownerA, info.ID, reads)
	if err != nil || len(got.Reads) != 1 || got.Reads[0].Label != "Device name" {
		t.Fatalf("SetReads = %+v, %v; want the read with its label trimmed", got.Reads, err)
	}
	// Info carries a copy: changing it changes nothing in the connection.
	got.Reads[0].Label = "changed"
	if again, _ := m.Get(ownerA, info.ID); again.Reads[0].Label != "Device name" {
		t.Errorf("Get after changing a returned copy = %+v, want the stored read", again.Reads)
	}

	_, err = m.SetReads(ownerA, info.ID, []device.Read{{Label: "Too many", Table: device.InputRegisters, Address: 0, Quantity: 126}})
	wantValidation(t, err, "reads[0].quantity")
	if again, _ := m.Get(ownerA, info.ID); len(again.Reads) != 1 {
		t.Errorf("reads after a refused change = %+v, want them unchanged", again.Reads)
	}

	// A settings change keeps the reads.
	s := info.Settings
	s.UnitID = 3
	if moved, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s); err != nil || len(moved.Reads) != 1 {
		t.Errorf("reads after UpdateSettings = %+v, %v; want them kept", moved.Reads, err)
	}
	if got, err := m.SetReads(ownerA, info.ID, nil); err != nil || len(got.Reads) != 0 {
		t.Errorf("SetReads(nil) = %+v, %v; want no reads", got.Reads, err)
	}
	if _, err := m.SetReads(ownerB, info.ID, reads); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetReads from another session = %v, want ErrNotFound", err)
	}
	if n := srv.Requests(); n != 0 {
		t.Errorf("the server received %d requests, want 0", n)
	}
}

// TestManager_UpdateSettings_concurrentUse changes the settings while
// reads and status queries run; with the race detector it checks that the
// client and settings are guarded.
func TestManager_UpdateSettings_concurrentUse(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = m.Read(context.Background(), ownerA, info.ID, ReadRequest{Function: modbus.ReadHoldingRegisters, Address: 0, Quantity: 1})
				_, _ = m.Get(ownerA, info.ID)
			}
		})
	}
	for i := range 10 {
		s := info.Settings
		s.UnitID = uint8(i + 1)
		if _, err := m.UpdateSettings(context.Background(), ownerA, info.ID, s); err != nil {
			t.Errorf("UpdateSettings %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
	got, _ := m.Get(ownerA, info.ID)
	if got.Settings.UnitID != 10 || got.Status.State != client.StateConnected {
		t.Errorf("after the changes = %+v, want unit 10, connected", got)
	}
	srv.WaitOpenConnections(t, 1, waitTimeout)
}
