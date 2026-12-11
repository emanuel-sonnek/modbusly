package session

import (
	"slices"
	"strings"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// RecentSize is the number of recent connections kept per session.
const RecentSize = 10

// Recent is the settings of a connection that recently reached the
// connected state in a session. Recent connections are kept in memory only
// and end with the session: Modbusly never writes them to disk, so nothing
// is stored without the user saving it as a device.
type Recent struct {
	// Settings as the connection had them; WriteMode is always ReadOnly,
	// since every connection starts read-only (ADR 0003).
	Settings Settings
	// At is when the connection was last opened or reconnected.
	At time.Time
}

// remember records the settings of a connection that is connected after
// an attempt, newest first. An entry for the same host, port and unit
// identifier is replaced, so that the latest name and timeouts are kept.
func (m *Manager) remember(owner string, info Info) {
	if info.Status.State != client.StateConnected {
		return
	}
	s := info.Settings
	s.WriteMode = ReadOnly
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, err := m.workspaceLocked(owner)
	if err != nil {
		return
	}
	ws.recent = slices.DeleteFunc(ws.recent, func(r Recent) bool {
		return strings.EqualFold(r.Settings.Host, s.Host) && r.Settings.Port == s.Port && r.Settings.UnitID == s.UnitID
	})
	ws.recent = slices.Insert(ws.recent, 0, Recent{Settings: s, At: m.now()})
	if len(ws.recent) > RecentSize {
		ws.recent = ws.recent[:RecentSize]
	}
}

// Recent returns the recent connections of owner, newest first.
func (m *Manager) Recent(owner string) ([]Recent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, err := m.workspaceLocked(owner)
	if err != nil {
		return nil, err
	}
	return slices.Clone(ws.recent), nil
}

// ClearRecent forgets the recent connections of owner. Open connections
// are not affected.
func (m *Manager) ClearRecent(owner string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, err := m.workspaceLocked(owner)
	if err != nil {
		return err
	}
	ws.recent = []Recent{}
	return nil
}
