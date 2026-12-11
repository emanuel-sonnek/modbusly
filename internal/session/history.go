package session

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/inspect"
)

// ErrEntryNotFound means the history of the connection has no entry with
// the requested sequence number: it never existed, was dropped as the
// history filled up, or was cleared.
var ErrEntryNotFound = errors.New("session: history entry not found")

// MaxTracedTransactions bounds the transactions kept per history entry. A
// device identification stream may take up to 256 transactions; only the
// last ones are kept, because they lead to the outcome.
const MaxTracedTransactions = 4

// DeviceIDTimeout bounds one device identification access as a whole. A
// stream may take up to 256 transactions, each with its own response
// timeout of up to 60 s; the bound stays below the HTTP server's write
// timeout of 90 s, so that the answer still reaches the browser. A request
// already sent when it expires stays outstanding until its own response
// timeout, as for any cancelled transaction.
const DeviceIDTimeout = 80 * time.Second

// OperationKind is what a history entry records.
type OperationKind int

const (
	// OpRead is a read of a data table (0x01–0x04).
	OpRead OperationKind = iota + 1
	// OpWrite is a write that reached the Modbus client (0x05, 0x06,
	// 0x0F, 0x10); refusals before that and replays are not operations.
	OpWrite
	// OpDeviceIdentification is a Read Device Identification access
	// (0x2B / 0x0E), stream or individual.
	OpDeviceIdentification
	// OpConnect is the connection attempt when a connection is opened.
	OpConnect
	// OpReconnect is an explicit reconnect.
	OpReconnect
	// OpConnectionLost is the end of a TCP connection that nobody closed:
	// closed by the server, broken by the network, or abandoned after a
	// framing error. Err says why.
	OpConnectionLost
	// OpSettingsChanged is the connection attempt with new settings after
	// the user changed them (UpdateSettings); Change says what changed.
	OpSettingsChanged
)

func (k OperationKind) String() string {
	switch k {
	case OpRead:
		return "read"
	case OpWrite:
		return "write"
	case OpDeviceIdentification:
		return "deviceIdentification"
	case OpConnect:
		return "connect"
	case OpReconnect:
		return "reconnect"
	case OpConnectionLost:
		return "connectionLost"
	case OpSettingsChanged:
		return "settingsChanged"
	}
	return "unknown"
}

// Exchange is one transaction of an operation as the history keeps it.
type Exchange struct {
	// Sent reports whether the request was handed to TCP.
	Sent          bool
	TransactionID uint16
	UnitID        uint8
	SentAt        time.Time
	// ReceivedAt is zero if no response arrived.
	ReceivedAt time.Time
	// Request and Response are the ADUs, MBAP header included, exactly as
	// sent and received. They are kept only while protocol tracing is on;
	// Response is nil if no response arrived.
	Request, Response []byte
	Deviations        []modbus.ProtocolDeviation
}

// RoundTrip returns the time from sending the request to reading its
// response, or 0 if either did not happen.
func (e Exchange) RoundTrip() time.Duration {
	if e.SentAt.IsZero() || e.ReceivedAt.IsZero() {
		return 0
	}
	return e.ReceivedAt.Sub(e.SentAt)
}

// HistoryEntry is one operation in a connection's history. It holds what
// happened, never written values: those are only in the frames, which are
// kept only while protocol tracing is on.
type HistoryEntry struct {
	// Seq numbers the entries of a connection from 1; it is never reused,
	// also not after the history was cleared.
	Seq  uint64
	Kind OperationKind
	// At is when the operation started; Duration how long it took, from
	// waiting for its turn on the connection to its end.
	At       time.Time
	Duration time.Duration
	// Function is the function code of a read, write or device
	// identification.
	Function modbus.FunctionCode
	// Address and Quantity are the items a read or write concerns.
	Address, Quantity uint16
	// DeviceIDCode and ObjectID are the access of a device
	// identification.
	DeviceIDCode modbus.ReadDeviceIDCode
	ObjectID     uint8
	// Outcome is the write outcome of an OpWrite.
	Outcome client.WriteOutcome
	// Transactions are the operation's transactions in order, at most
	// MaxTracedTransactions: the last ones. Omitted counts the earlier
	// ones that were left out.
	Transactions []Exchange
	Omitted      int
	// Traced reports whether protocol tracing was on, so that the
	// transactions carry their frames.
	Traced bool
	// Err is the error of the operation: the *client.TransactionError of
	// a failed transaction, the error of a connection attempt, or the
	// cause of a connection loss. Nil on success.
	Err error
	// Change is what an OpSettingsChanged changed; nil for other kinds.
	Change *SettingsChange
}

// Endpoint is where a connection's requests go: the server's address and
// the unit identifier in every request (TCP §4.4.1.2).
type Endpoint struct {
	Host   string
	Port   uint16
	UnitID uint8
}

// SettingsChange is what a change of a connection's settings changed.
type SettingsChange struct {
	From, To Endpoint
	// WriteModeReset reports that writes were enabled and the endpoint
	// changed, so that the write mode returned to read-only.
	WriteModeReset bool
}

// FrameFields are the annotated fields of one transaction's frames.
type FrameFields struct {
	Request, Response []inspect.Field
}

// Fields annotates the frames of every transaction of e field by field
// (package inspect); a transaction without recorded frames has none.
func (e HistoryEntry) Fields() []FrameFields {
	out := make([]FrameFields, len(e.Transactions))
	for i, x := range e.Transactions {
		if x.Request != nil {
			out[i].Request = inspect.Request(x.Request)
		}
		if x.Response != nil {
			out[i].Response = inspect.Response(x.Response, x.Request)
		}
	}
	return out
}

// History is a snapshot of a connection's history.
type History struct {
	// Trace reports whether protocol tracing is on.
	Trace bool
	// Size is the number of entries kept at most; Dropped counts the
	// entries dropped because the history was full since it was last
	// cleared.
	Size    int
	Dropped uint64
	// Entries are oldest first.
	Entries []HistoryEntry
}

// history is the bounded operation history of a connection; the
// Connection's mu guards it.
type history struct {
	trace   bool
	next    uint64
	dropped uint64
	entries []HistoryEntry
}

// recordLocked adds e with the next sequence number and returns that
// number; the caller holds c.mu. When the history is full, the oldest
// entry is dropped.
func (c *Connection) recordLocked(e HistoryEntry) uint64 {
	h := &c.history
	h.next++
	e.Seq = h.next
	if !h.trace {
		for i := range e.Transactions {
			e.Transactions[i].Request, e.Transactions[i].Response = nil, nil
		}
	}
	e.Traced = h.trace
	if len(h.entries) >= c.limits.HistorySize {
		h.entries = slices.Delete(h.entries, 0, 1)
		h.dropped++
	}
	h.entries = append(h.entries, e)
	return e.Seq
}

// record is recordLocked for a caller that does not hold c.mu.
func (c *Connection) record(e HistoryEntry) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recordLocked(e)
}

// exchanges converts transactions of the client into history exchanges,
// keeping the last MaxTracedTransactions. Frames are taken as bytes here
// and dropped when the entry is recorded without tracing.
func exchanges(results ...client.Result) ([]Exchange, int) {
	omitted := max(0, len(results)-MaxTracedTransactions)
	results = results[omitted:]
	out := make([]Exchange, 0, len(results))
	for _, r := range results {
		if r.Request.PDU == nil {
			// Not even built: refused before the client had a request.
			continue
		}
		x := Exchange{
			Sent:          !r.SentAt.IsZero(),
			TransactionID: r.Request.TransactionID,
			UnitID:        r.Request.UnitID,
			SentAt:        r.SentAt,
			ReceivedAt:    r.ReceivedAt,
			Deviations:    slices.Clone(r.Deviations),
		}
		if x.Sent {
			x.Request, _ = r.Request.MarshalBinary()
		}
		if !r.ReceivedAt.IsZero() {
			// The client read this ADU, so it has a valid size and
			// marshals without error.
			x.Response, _ = r.Response.MarshalBinary()
		}
		out = append(out, x)
	}
	return out, omitted
}

// History returns the history of the connection id of owner.
func (m *Manager) History(owner, id string) (History, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return History{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return History{
		Trace:   c.history.trace,
		Size:    c.limits.HistorySize,
		Dropped: c.history.dropped,
		Entries: slices.Clone(c.history.entries),
	}, nil
}

// HistoryEntry returns the entry seq of the connection's history, or
// ErrEntryNotFound.
func (m *Manager) HistoryEntry(owner, id string, seq uint64) (HistoryEntry, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return HistoryEntry{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i, found := slices.BinarySearchFunc(c.history.entries, seq, func(e HistoryEntry, seq uint64) int {
		return cmp.Compare(e.Seq, seq)
	})
	if !found {
		return HistoryEntry{}, ErrEntryNotFound
	}
	return c.history.entries[i], nil
}

// ClearHistory removes every entry of the connection's history; sequence
// numbers continue where they were.
func (m *Manager) ClearHistory(owner, id string) error {
	c, err := m.lookup(owner, id)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.history.entries, c.history.dropped = nil, 0
	c.mu.Unlock()
	return nil
}

// SetTrace switches protocol tracing of the connection on or off. While it
// is on, the history keeps the frames of each operation; switching it off
// keeps the frames already recorded until their entries are dropped or
// cleared.
func (m *Manager) SetTrace(owner, id string, on bool) (Info, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return Info{}, err
	}
	c.mu.Lock()
	c.history.trace = on
	c.mu.Unlock()
	return c.info(), nil
}

// watch records the losses of cl in the connection's history until w is
// ended. A loss is the client's change to StateLost; the time recorded is
// when watch saw it, at once after the change.
func (c *Connection) watch(cl *client.Client, w *watcher, now func() time.Time) {
	defer close(w.done)
	st, changed := cl.Watch()
	lost := st.State == client.StateLost
	for {
		select {
		case <-w.stop:
			return
		case <-changed:
		}
		st, changed = cl.Watch()
		if st.State == client.StateLost && !lost {
			c.record(HistoryEntry{Kind: OpConnectionLost, At: now(), Err: st.Err})
		}
		lost = st.State == client.StateLost
	}
}

// DeviceIDRequest is a Read Device Identification access (APP §6.21):
// Code 0x01–0x03 reads a category by stream access from object 0, Code
// 0x04 reads the one object ObjectID.
type DeviceIDRequest struct {
	Code     modbus.ReadDeviceIDCode
	ObjectID uint8
}

// DeviceIDResult is the outcome of a device identification: the
// conformity level and objects the device reported, or the error, always
// with the transactions.
type DeviceIDResult struct {
	Request    DeviceIDRequest
	Conformity modbus.ConformityLevel
	// Objects are nil unless the access succeeded.
	Objects      []modbus.DeviceObject
	Transactions []client.Result
	// Err is the *client.TransactionError of the transaction that failed.
	Err error
	// HistoryID is the sequence number of the history entry.
	HistoryID uint64
}

// ReadDeviceIdentification reads the device identification of the
// connection id of owner. It is a read: allowed in read-only mode, and a
// stream's continuation requests are part of the one access, not retries
// (APP §6.21). As for Read, the returned error covers only what kept the
// access from reaching the client.
func (m *Manager) ReadDeviceIdentification(ctx context.Context, owner, id string, req DeviceIDRequest) (DeviceIDResult, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return DeviceIDResult{}, err
	}
	switch {
	case req.Code.Stream():
		if req.ObjectID != 0 {
			return DeviceIDResult{}, invalid("objectId", "a stream access starts at object 0; name an object only for individual access (code 4)")
		}
	case req.Code == modbus.ReadDeviceIDIndividual:
	default:
		return DeviceIDResult{}, invalid("readDeviceIdCode", "must be 1 (basic), 2 (regular), 3 (extended) or 4 (one object)")
	}

	ctx, cancel := context.WithTimeout(ctx, m.deviceIDTimeout)
	defer cancel()
	res := DeviceIDResult{Request: req}
	start := m.now()
	if req.Code == modbus.ReadDeviceIDIndividual {
		r, err := c.current().ReadDeviceIdentificationObject(ctx, req.ObjectID)
		res.Err = err
		if r.Request.PDU != nil {
			res.Transactions = []client.Result{r.Result}
		}
		if err == nil {
			res.Conformity, res.Objects = r.Conformity, []modbus.DeviceObject{*r.Object}
		}
	} else {
		r, err := c.current().ReadDeviceIdentification(ctx, req.Code)
		res.Err, res.Transactions = err, r.Transactions
		if err == nil {
			res.Conformity, res.Objects = r.Conformity, r.Objects
		}
	}
	x, omitted := exchanges(res.Transactions...)
	res.HistoryID = c.record(HistoryEntry{
		Kind:         OpDeviceIdentification,
		At:           start,
		Duration:     m.now().Sub(start),
		Function:     modbus.EncapsulatedInterfaceTransport,
		DeviceIDCode: req.Code,
		ObjectID:     req.ObjectID,
		Transactions: x,
		Omitted:      omitted,
		Err:          res.Err,
	})
	return res, nil
}
