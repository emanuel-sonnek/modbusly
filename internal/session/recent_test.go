package session

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

func TestManager_nameAndDeviceReference(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	s := settingsFor(t, srv.Addr())
	s.Name = "Boiler room meter ä"
	s.DeviceID = strings.Repeat("ab", 16)

	info := open(t, m, ownerA, s)
	if info.Settings.Name != s.Name || info.Settings.DeviceID != s.DeviceID {
		t.Errorf("settings = %+v; want the name and the device reference kept", info.Settings)
	}
	got, err := m.Get(ownerA, info.ID)
	if err != nil || got.Settings.Name != s.Name {
		t.Errorf("Get = %+v, %v; want the name", got.Settings, err)
	}
	if info.WriteMode != ReadOnly {
		t.Error("a connection with a device reference does not start read-only")
	}
}

func TestManager_SetDeviceID(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	info := open(t, m, ownerA, settingsFor(t, srv.Addr()))
	id := strings.Repeat("cd", 16)

	got, err := m.SetDeviceID(ownerA, info.ID, id)
	if err != nil || got.Settings.DeviceID != id {
		t.Fatalf("SetDeviceID = %+v, %v; want the reference set", got.Settings, err)
	}
	if again, _ := m.Get(ownerA, info.ID); again.Settings.DeviceID != id || again.Settings.Host != info.Settings.Host {
		t.Errorf("Get after SetDeviceID = %+v; want the reference and the other settings unchanged", again.Settings)
	}
	if got, err := m.SetDeviceID(ownerA, info.ID, ""); err != nil || got.Settings.DeviceID != "" {
		t.Errorf("SetDeviceID(\"\") = %+v, %v; want no reference", got.Settings, err)
	}
	_, err = m.SetDeviceID(ownerA, info.ID, "../device")
	wantValidation(t, err, "deviceId")
	if _, err := m.SetDeviceID(ownerB, info.ID, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetDeviceID from another session = %v, want ErrNotFound", err)
	}
	if n := srv.Requests(); n != 0 {
		t.Errorf("the server received %d requests, want 0: a reference sends nothing", n)
	}
}

func TestManager_recentConnections(t *testing.T) {
	srvA := modbustest.NewServer(t, modbustest.Config{Size: 10})
	srvB := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { now = now.Add(time.Second); return now }

	if recent, err := m.Recent(ownerA); err != nil || len(recent) != 0 {
		t.Fatalf("Recent of a new session = %v, %v; want none", recent, err)
	}

	a := settingsFor(t, srvA.Addr())
	a.Name = "first"
	a.WriteMode = WritesEnabled
	infoA := open(t, m, ownerA, a)
	open(t, m, ownerA, settingsFor(t, srvB.Addr()))

	recent, err := m.Recent(ownerA)
	if err != nil || len(recent) != 2 {
		t.Fatalf("Recent = %v, %v; want two entries", recent, err)
	}
	if recent[0].Settings.Host+fmt.Sprint(recent[0].Settings.Port) != hostPort(t, srvB.Addr()) {
		t.Errorf("newest entry = %+v, want the second connection", recent[0].Settings)
	}
	if recent[1].Settings.Name != "first" || recent[1].Settings.WriteMode != ReadOnly {
		t.Errorf("older entry = %+v; want its name, and read-only whatever the connection started with", recent[1].Settings)
	}

	// Reconnecting the first connection moves it to the front, once.
	if _, err := m.Reconnect(t.Context(), ownerA, infoA.ID); err != nil {
		t.Fatal(err)
	}
	recent, _ = m.Recent(ownerA)
	if len(recent) != 2 || recent[0].Settings.Name != "first" || !recent[0].At.After(recent[1].At) {
		t.Errorf("after a reconnect: %+v; want the first connection newest and no duplicate", recent)
	}

	// Recent connections belong to their session.
	if other, _ := m.Recent(ownerB); len(other) != 0 {
		t.Errorf("Recent of another session = %v, want none", other)
	}

	if err := m.ClearRecent(ownerA); err != nil {
		t.Fatal(err)
	}
	if recent, _ := m.Recent(ownerA); len(recent) != 0 {
		t.Errorf("Recent after ClearRecent = %v, want none", recent)
	}
	if list, _ := m.List(ownerA); len(list) != 2 {
		t.Errorf("ClearRecent closed connections: %d left, want 2", len(list))
	}
}

func TestManager_recentConnectionsKeepOnlyConnectedAttempts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens on addr now
	m := newManager(t, Limits{})
	s := settingsFor(t, addr)
	s.DialTimeout = time.Second
	if _, err := m.Open(t.Context(), ownerA, s); err != nil {
		t.Fatal(err)
	}
	if recent, _ := m.Recent(ownerA); len(recent) != 0 {
		t.Errorf("Recent after a failed attempt = %v, want none", recent)
	}
}

func TestManager_recentConnectionsAreBoundedAndDeduplicated(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{MaxConnections: 2 * RecentSize})
	for unit := range RecentSize + 3 {
		s := settingsFor(t, srv.Addr())
		s.UnitID = uint8(unit)
		info := open(t, m, ownerA, s)
		if err := m.Close(ownerA, info.ID); err != nil {
			t.Fatal(err)
		}
	}
	// The same endpoint and unit again, with another name and timeout.
	s := settingsFor(t, srv.Addr())
	s.UnitID = RecentSize + 2
	s.Name = "renamed"
	s.ResponseTimeout = 5 * time.Second
	open(t, m, ownerA, s)

	recent, err := m.Recent(ownerA)
	if err != nil || len(recent) != RecentSize {
		t.Fatalf("Recent = %d entries, %v; want %d", len(recent), err, RecentSize)
	}
	first := recent[0].Settings
	if first.UnitID != RecentSize+2 || first.Name != "renamed" || first.ResponseTimeout != 5*time.Second {
		t.Errorf("newest = %+v; want the latest settings of unit %d", first, RecentSize+2)
	}
	if recent[1].Settings.UnitID != RecentSize+1 || recent[RecentSize-1].Settings.UnitID != 3 {
		t.Errorf("units %d … %d kept; want %d … 3, the oldest dropped", recent[1].Settings.UnitID, recent[RecentSize-1].Settings.UnitID, RecentSize+1)
	}
}

func TestManager_recentConnectionsEndWithTheSession(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.Config{Size: 10})
	m := newManager(t, Limits{})
	open(t, m, ownerA, settingsFor(t, srv.Addr()))
	m.EndSession(ownerA)
	if _, err := m.Recent(ownerA); !errors.Is(err, ErrSessionEnded) {
		t.Errorf("Recent after EndSession = %v, want ErrSessionEnded", err)
	}
	m.StartSession(ownerA)
	if recent, _ := m.Recent(ownerA); len(recent) != 0 {
		t.Errorf("Recent of a restarted session = %v, want none", recent)
	}
	if err := m.ClearRecent("unknown"); !errors.Is(err, ErrSessionEnded) {
		t.Errorf("ClearRecent of an unknown session = %v, want ErrSessionEnded", err)
	}
}

func hostPort(t *testing.T, addr string) string {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return host + port
}
