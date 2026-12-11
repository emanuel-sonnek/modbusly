// Package session is the application layer between the HTTP API and the
// Modbus client: it owns the connections of every browser session, keeps
// each connection's write mode and write journal, and runs reads and
// writes through internal/modbus/client. It never builds frames.
//
// Every operation names the session that asks for it (the owner). A
// connection is visible only to the session that opened it; for any other
// session it does not exist (docs/security.md, "Session ownership"). When
// a session ends, its connections are closed.
//
// Writes follow ADR 0003: a connection starts read-only, a write is sent
// at most once and only while writes are enabled, and a request
// identifier that was seen before returns the recorded outcome instead of
// sending again.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// Errors of the Manager. Transaction errors of the Modbus client are not
// among them: they are part of a ReadResult or WriteResult.
var (
	// ErrNotFound means the connection does not exist for this session,
	// whether it never existed, was closed or belongs to another session.
	ErrNotFound = errors.New("session: connection not found")
	// ErrSessionEnded means the session has ended or was never started.
	ErrSessionEnded = errors.New("session: session ended")
	// ErrShutdown means the Manager is shutting down.
	ErrShutdown = errors.New("session: shutting down")
	// ErrConnectionLimit means the session has the maximum number of
	// connections open.
	ErrConnectionLimit = errors.New("session: connection limit reached")
	// ErrReadOnly means a write was refused because writes are not
	// enabled on the connection. Nothing was sent.
	ErrReadOnly = errors.New("session: connection is read-only")
	// ErrRequestIDReused means a write carries the request identifier of
	// an earlier, different write. Nothing was sent.
	ErrRequestIDReused = errors.New("session: request identifier used for a different write")
	// ErrWriteInProgress means a write with the same request identifier
	// is still running. Nothing was sent.
	ErrWriteInProgress = errors.New("session: write with this request identifier in progress")
)

// ValidationError reports an invalid field of a request. Nothing was sent.
type ValidationError struct {
	// Field names the field as the HTTP API does, for example "quantity".
	Field  string
	Detail string
}

func (e *ValidationError) Error() string {
	return "session: invalid " + e.Field + ": " + e.Detail
}

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Detail: fmt.Sprintf(format, args...)}
}

// Limits bound the resources of one session (docs/api.md, "Limits").
type Limits struct {
	// MaxConnections is the number of connections a session may have.
	MaxConnections int
	// JournalSize is the number of write journal entries kept per
	// connection; the oldest are dropped first, and with them the record
	// of their request identifiers.
	JournalSize int
	// HistorySize is the number of operation history entries kept per
	// connection; the oldest are dropped first.
	HistorySize int
}

// DefaultLimits are the limits used when a field of Limits is zero.
var DefaultLimits = Limits{MaxConnections: 16, JournalSize: 1000, HistorySize: 200}

// WriteMode is the write mode of a connection (GLOSSARY.md). The zero
// value is ReadOnly.
type WriteMode int

const (
	// ReadOnly refuses every write without sending it.
	ReadOnly WriteMode = iota
	// WritesEnabled allows writes, each sent at most once.
	WritesEnabled
)

func (m WriteMode) String() string {
	if m == WritesEnabled {
		return "enabled"
	}
	return "readOnly"
}

// MaxNameLength is the number of characters of a connection name.
const MaxNameLength = 64

// Settings describe the server endpoint and timing of a connection.
type Settings struct {
	// Name is an optional label for the connection, at most MaxNameLength
	// characters without control or formatting characters.
	Name string
	// DeviceID optionally names the saved device the settings came
	// from, as 32 hexadecimal digits. It is a reference for display only:
	// the settings are a copy, so changing or deleting the device does
	// not change the connection.
	DeviceID string
	// Host is an IP address or host name; Port 1–65535.
	Host string
	Port uint16
	// UnitID is sent in every request; it has no default (TCP §4.4.1.2).
	UnitID uint8
	// DialTimeout and ResponseTimeout follow client.Config; zero means
	// the client's default.
	DialTimeout     time.Duration
	ResponseTimeout time.Duration
	// WriteMode is the initial write mode; ReadOnly unless chosen.
	WriteMode WriteMode
}

// Info is a snapshot of a connection.
type Info struct {
	ID       string
	Settings Settings
	// Reads are the connection's own saved reads, kept in memory only
	// (SetReads); a copy.
	Reads     []device.Read
	WriteMode WriteMode
	// Trace reports whether protocol tracing is on (SetTrace).
	Trace   bool
	Status  client.Status
	Created time.Time
}

// Manager owns the connections of all sessions. It is safe for concurrent
// use. Create it with NewManager.
type Manager struct {
	limits Limits
	logger *slog.Logger
	now    func() time.Time
	// deviceIDTimeout is DeviceIDTimeout; tests shorten it.
	deviceIDTimeout time.Duration

	mu       sync.Mutex
	sessions map[string]*workspace
	closed   bool
}

// workspace holds the connections of one session and the settings it
// connected with recently.
type workspace struct {
	conns  map[string]*Connection
	recent []Recent
}

// NewManager returns a Manager with limits; zero fields take
// DefaultLimits. A nil logger discards the log.
func NewManager(limits Limits, logger *slog.Logger) *Manager {
	if limits.MaxConnections <= 0 {
		limits.MaxConnections = DefaultLimits.MaxConnections
	}
	if limits.JournalSize <= 0 {
		limits.JournalSize = DefaultLimits.JournalSize
	}
	if limits.HistorySize <= 0 {
		limits.HistorySize = DefaultLimits.HistorySize
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Manager{limits: limits, logger: logger, now: time.Now, deviceIDTimeout: DeviceIDTimeout, sessions: map[string]*workspace{}}
}

// Limits returns the limits in effect.
func (m *Manager) Limits() Limits { return m.limits }

// StartSession prepares the resources of a new session. Operations of a
// session that was not started fail with ErrSessionEnded.
func (m *Manager) StartSession(owner string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	if _, ok := m.sessions[owner]; !ok {
		m.sessions[owner] = &workspace{conns: map[string]*Connection{}, recent: []Recent{}}
	}
}

// EndSession closes every connection of the session and forgets it.
// Operations still running on those connections fail as the client
// reports for a closed connection.
func (m *Manager) EndSession(owner string) {
	m.mu.Lock()
	ws := m.sessions[owner]
	delete(m.sessions, owner)
	m.mu.Unlock()
	if ws != nil {
		closeAll(ws.conns)
	}
}

// Shutdown closes every connection of every session; afterwards every
// operation fails with ErrShutdown.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	all := map[string]*Connection{}
	for _, ws := range m.sessions {
		for id, c := range ws.conns {
			all[id] = c
		}
	}
	m.sessions = map[string]*workspace{}
	m.mu.Unlock()
	closeAll(all)
}

// closeAll closes the connections in parallel, so that ending a session
// takes as long as the slowest close, not their sum.
func closeAll(conns map[string]*Connection) {
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Go(c.close)
	}
	wg.Wait()
}

// Connection is one connection of a session.
type Connection struct {
	id      string
	created time.Time
	limits  Limits

	// lifecycle serialises Connect calls and settings changes, so that
	// reconnects of one connection run one after another.
	lifecycle sync.Mutex

	// mu guards the fields below. The settings and the client change
	// together when the user edits the settings (UpdateSettings).
	mu        sync.Mutex
	settings  Settings
	client    *client.Client
	watcher   *watcher
	closed    bool
	reads     []device.Read
	writeMode WriteMode
	journal   []JournalEntry
	writes    map[string]*pendingWrite
	history   history
}

// watcher ends the goroutine that watches one client for connection
// losses.
type watcher struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func newWatcher() *watcher {
	return &watcher{stop: make(chan struct{}), done: make(chan struct{})}
}

// end stops the watch and waits until it has ended. It is idempotent.
func (w *watcher) end() {
	w.once.Do(func() { close(w.stop) })
	<-w.done
}

// current returns the connection's client. Requests use the client they
// got: one that a settings change replaced meanwhile is closed, so they
// end as on a reconnect and are never sent again (ADR 0003).
func (c *Connection) current() *client.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.client
}

// close closes the client and ends the watch for connection losses. It is
// idempotent, and after it the client is never replaced.
func (c *Connection) close() {
	c.mu.Lock()
	c.closed = true
	cl, w := c.client, c.watcher
	c.mu.Unlock()
	_ = cl.Close()
	w.end()
}

// replace closes the client and installs cl with settings s, watched for
// losses from now on. Nothing queued or outstanding on the old client is
// sent again. With readOnly, the write mode returns to read-only in the
// same step, so that no write sees the new client with writes enabled;
// reset reports whether writes were enabled. ok is false, and cl closed,
// if the connection was closed meanwhile. The caller holds c.lifecycle.
func (c *Connection) replace(cl *client.Client, s Settings, readOnly bool, now func() time.Time) (reset, ok bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = cl.Close()
		return false, false
	}
	old, oldWatch := c.client, c.watcher
	w := newWatcher()
	c.client, c.settings, c.watcher = cl, s, w
	if readOnly {
		reset = c.writeMode != ReadOnly
		c.writeMode = ReadOnly
	}
	c.mu.Unlock()
	_ = old.Close()
	oldWatch.end()
	go c.watch(cl, w, now)
	return reset, true
}

// pendingWrite is the record of one request identifier.
type pendingWrite struct {
	req    WriteRequest
	done   chan struct{} // closed when result is set
	result WriteResult
}

func (c *Connection) info() Info {
	c.mu.Lock()
	settings, mode, trace, cl := c.settings, c.writeMode, c.history.trace, c.client
	reads := slices.Clone(c.reads)
	c.mu.Unlock()
	if reads == nil {
		reads = []device.Read{}
	}
	return Info{ID: c.id, Settings: settings, Reads: reads, WriteMode: mode, Trace: trace, Status: cl.Status(), Created: c.created}
}

// newID returns a random identifier of 128 bits as 32 hexadecimal digits
// (docs/security.md: IDs are random, never sequential).
func newID() string {
	b := make([]byte, 16)
	// crypto/rand.Read never returns an error since Go 1.24.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// validateSettings checks what client.Config does not: the name and
// device reference, the host is given and not absurdly long, the port is
// not 0 and the write mode is known. The client checks the syntax of host
// and port.
func validateSettings(s Settings) error {
	if err := validateName(s.Name); err != nil {
		return err
	}
	if s.DeviceID != "" && !idPattern.MatchString(s.DeviceID) {
		return invalid("deviceId", "must be 32 lower-case hexadecimal digits")
	}
	if s.Host == "" {
		return invalid("host", "must not be empty")
	}
	if len(s.Host) > 253 {
		return invalid("host", "must have at most 253 characters")
	}
	if s.Port == 0 {
		return invalid("port", "must be from 1 to 65535")
	}
	if s.WriteMode != ReadOnly && s.WriteMode != WritesEnabled {
		return invalid("writeMode", "unknown write mode")
	}
	return nil
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// validateName allows an empty name, or one of valid UTF-8 with at most
// MaxNameLength characters and no control or formatting characters, which
// could hide or reorder what the name shows.
func validateName(name string) error {
	if !utf8.ValidString(name) {
		return invalid("name", "must be valid UTF-8")
	}
	if strings.TrimSpace(name) != name {
		return invalid("name", "must not start or end with white space")
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return invalid("name", "must have at most %d characters", MaxNameLength)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return invalid("name", "must not contain control or formatting characters")
		}
	}
	return nil
}

// Open creates a connection for owner and connects it within its dial
// timeout or until ctx ends. A failed connection attempt still creates the
// connection, disconnected with the cause in its status, so that it can be
// reconnected; only invalid settings, the connection limit and an ended
// session are errors.
func (m *Manager) Open(ctx context.Context, owner string, s Settings) (Info, error) {
	if err := validateSettings(s); err != nil {
		return Info{}, err
	}
	cl, err := client.New(client.Config{
		Address:         net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port))),
		UnitID:          s.UnitID,
		DialTimeout:     s.DialTimeout,
		ResponseTimeout: s.ResponseTimeout,
	})
	if err != nil {
		return Info{}, configError(err)
	}
	cfg := cl.Config()
	s.DialTimeout, s.ResponseTimeout = cfg.DialTimeout, cfg.ResponseTimeout
	c := &Connection{
		id:        newID(),
		settings:  s,
		client:    cl,
		watcher:   newWatcher(),
		created:   m.now(),
		limits:    m.limits,
		writeMode: s.WriteMode,
		writes:    map[string]*pendingWrite{},
	}

	m.mu.Lock()
	ws, err := m.workspaceLocked(owner)
	if err == nil && len(ws.conns) >= m.limits.MaxConnections {
		err = ErrConnectionLimit
	}
	if err != nil {
		m.mu.Unlock()
		return Info{}, err
	}
	ws.conns[c.id] = c
	m.mu.Unlock()
	// Started before connecting, so that a loss right after the connection
	// is up is seen. Every path that removes c from ws closes it, which
	// ends the goroutine.
	go c.watch(cl, c.watcher, m.now)

	m.logger.Info("connection opened", "connection", c.id, "address", cfg.Address, "unit", s.UnitID, "writeMode", s.WriteMode.String())
	c.connect(ctx, HistoryEntry{Kind: OpConnect}, m.now, m.logger)
	if err := m.stillOwned(owner, c); err != nil {
		return Info{}, err
	}
	info := c.info()
	m.remember(owner, info)
	return info, nil
}

// stillOwned reports whether c still belongs to owner after a connection
// attempt. If the session ended, the Manager shut down or the connection
// was closed while the attempt ran, their Close may have come before the
// attempt began and found nothing to close; the new TCP connection is then
// closed here, so that none is left without an owner.
func (m *Manager) stillOwned(owner string, c *Connection) error {
	m.mu.Lock()
	ws, err := m.workspaceLocked(owner)
	if err == nil && ws.conns[c.id] != c {
		err = ErrNotFound
	}
	m.mu.Unlock()
	if err != nil {
		c.close()
	}
	return err
}

// configError turns an invalid client configuration into a
// ValidationError. The client names the offending setting in its message;
// its address combines host and port, which are checked here before.
func configError(err error) error {
	if !errors.Is(err, client.ErrConfig) {
		return err
	}
	field := "host"
	switch msg := err.Error(); {
	case strings.Contains(msg, "dial timeout"):
		field = "connectTimeoutMs"
	case strings.Contains(msg, "response timeout"):
		field = "responseTimeoutMs"
	}
	return &ValidationError{Field: field, Detail: err.Error()}
}

// connect connects the client, one attempt at a time per connection. The
// outcome is part of the connection's status and is recorded in its
// history as entry, with its time and error filled in.
func (c *Connection) connect(ctx context.Context, entry HistoryEntry, now func() time.Time, logger *slog.Logger) {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	start := now()
	err := c.current().Connect(ctx)
	entry.At, entry.Duration, entry.Err = start, now().Sub(start), err
	c.record(entry)
	if err != nil {
		logger.Info("connection attempt failed", "connection", c.id, "error", err)
	}
}

// workspaceLocked returns the workspace of owner; the caller holds m.mu.
func (m *Manager) workspaceLocked(owner string) (*workspace, error) {
	if m.closed {
		return nil, ErrShutdown
	}
	ws, ok := m.sessions[owner]
	if !ok {
		return nil, ErrSessionEnded
	}
	return ws, nil
}

// lookup returns the connection id of owner.
func (m *Manager) lookup(owner, id string) (*Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, err := m.workspaceLocked(owner)
	if err != nil {
		return nil, err
	}
	c, ok := ws.conns[id]
	if !ok {
		return nil, ErrNotFound
	}
	return c, nil
}

// List returns the connections of owner, oldest first.
func (m *Manager) List(owner string) ([]Info, error) {
	m.mu.Lock()
	ws, err := m.workspaceLocked(owner)
	var conns []*Connection
	if err == nil {
		for _, c := range ws.conns {
			conns = append(conns, c)
		}
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	infos := make([]Info, 0, len(conns))
	for _, c := range conns {
		infos = append(infos, c.info())
	}
	slices.SortFunc(infos, func(a, b Info) int {
		if d := a.Created.Compare(b.Created); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return infos, nil
}

// Get returns the connection id of owner.
func (m *Manager) Get(owner, id string) (Info, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	return c.info(), nil
}

// SetWriteMode changes the write mode of a connection. Writes already
// running are not affected.
func (m *Manager) SetWriteMode(owner, id string, mode WriteMode) (Info, error) {
	if mode != ReadOnly && mode != WritesEnabled {
		return Info{}, invalid("writeMode", "unknown write mode")
	}
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	c.mu.Lock()
	old := c.writeMode
	c.writeMode = mode
	c.mu.Unlock()
	if old != mode {
		m.logger.Info("write mode changed", "connection", id, "writeMode", mode.String())
	}
	return c.info(), nil
}

// SetReads replaces the connection's own saved reads: reads the user
// keeps on a connection before, or instead of, saving it as a device
// (docs/devices.md). They follow the rules of a device's saved reads
// (device.CheckReads), live in memory only and end with the connection;
// setting them sends nothing to the server.
func (m *Manager) SetReads(owner, id string, reads []device.Read) (Info, error) {
	checked, err := device.CheckReads(reads)
	if err != nil {
		var ve *device.ValidationError
		if errors.As(err, &ve) {
			return Info{}, &ValidationError{Field: ve.Field, Detail: ve.Detail}
		}
		return Info{}, err
	}
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	c.mu.Lock()
	c.reads = checked
	c.mu.Unlock()
	return c.info(), nil
}

// SetDeviceID changes the connection's reference to a saved device: the
// device its settings now belong to, or none for the empty string. Like
// the reference given when opening, it is for display only; it changes
// no setting and sends nothing to the server.
func (m *Manager) SetDeviceID(owner, id, deviceID string) (Info, error) {
	if deviceID != "" && !idPattern.MatchString(deviceID) {
		return Info{}, invalid("deviceId", "must be 32 lower-case hexadecimal digits")
	}
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	c.mu.Lock()
	c.settings.DeviceID = deviceID
	c.mu.Unlock()
	return c.info(), nil
}

// Reconnect closes the connection's TCP connection, if any, and connects
// again. Nothing that was queued or outstanding on the old connection is
// sent again (ADR 0003).
func (m *Manager) Reconnect(ctx context.Context, owner, id string) (Info, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	c.lifecycle.Lock()
	_ = c.current().Close()
	c.lifecycle.Unlock()
	c.connect(ctx, HistoryEntry{Kind: OpReconnect}, m.now, m.logger)
	if err := m.stillOwned(owner, c); err != nil {
		return Info{}, err
	}
	info := c.info()
	m.logger.Info("connection reconnected", "connection", id, "state", info.Status.State.String())
	m.remember(owner, info)
	return info, nil
}

// UpdateSettings changes the settings of an open connection (its name,
// endpoint, unit identifier and timeouts) and keeps its ID, journal and
// history. A change of anything but the name closes the TCP connection and
// connects again with the new settings, like Reconnect: nothing queued or
// outstanding is sent again (ADR 0003). If host, port or unit identifier
// change, the write mode returns to read-only, so that writes enabled for
// one server never apply to another without the user enabling them again
// (ADR 0003). The device reference and write mode of s are ignored.
func (m *Manager) UpdateSettings(ctx context.Context, owner, id string, s Settings) (Info, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	c.mu.Lock()
	old := c.settings
	c.mu.Unlock()
	s.DeviceID, s.WriteMode = old.DeviceID, ReadOnly
	if err := validateSettings(s); err != nil {
		return Info{}, err
	}
	cl, err := client.New(client.Config{
		Address:         net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port))),
		UnitID:          s.UnitID,
		DialTimeout:     s.DialTimeout,
		ResponseTimeout: s.ResponseTimeout,
	})
	if err != nil {
		return Info{}, configError(err)
	}
	cfg := cl.Config()
	s.DialTimeout, s.ResponseTimeout = cfg.DialTimeout, cfg.ResponseTimeout

	c.lifecycle.Lock()
	c.mu.Lock()
	old = c.settings
	s.DeviceID = old.DeviceID
	same := s.Host == old.Host && s.Port == old.Port && s.UnitID == old.UnitID &&
		s.DialTimeout == old.DialTimeout && s.ResponseTimeout == old.ResponseTimeout
	if same {
		// Only the name changed: nothing on the wire does.
		c.settings.Name = s.Name
		c.mu.Unlock()
		c.lifecycle.Unlock()
		_ = cl.Close()
		info := c.info()
		m.remember(owner, info)
		return info, nil
	}
	c.mu.Unlock()
	change := &SettingsChange{
		From: Endpoint{Host: old.Host, Port: old.Port, UnitID: old.UnitID},
		To:   Endpoint{Host: s.Host, Port: s.Port, UnitID: s.UnitID},
	}
	reset, ok := c.replace(cl, s, change.From != change.To, m.now)
	c.lifecycle.Unlock()
	if !ok {
		return Info{}, ErrNotFound
	}
	change.WriteModeReset = reset

	m.logger.Info("connection settings changed", "connection", id, "address", cfg.Address, "unit", s.UnitID, "writeModeReset", change.WriteModeReset)
	c.connect(ctx, HistoryEntry{Kind: OpSettingsChanged, Change: change}, m.now, m.logger)
	if err := m.stillOwned(owner, c); err != nil {
		return Info{}, err
	}
	info := c.info()
	m.remember(owner, info)
	return info, nil
}

// Close closes the connection and forgets it, together with its journal
// and history.
func (m *Manager) Close(owner, id string) error {
	m.mu.Lock()
	ws, err := m.workspaceLocked(owner)
	var c *Connection
	if err == nil {
		c = ws.conns[id]
		if c == nil {
			err = ErrNotFound
		}
		delete(ws.conns, id)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	c.close()
	m.logger.Info("connection closed", "connection", id)
	return nil
}
