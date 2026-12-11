package session

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// ReadRequest reads Quantity items of one data table from the zero-based
// Address. Function is one of the read function codes 0x01–0x04 (APP
// §6.1–§6.4); larger ranges than one request allows are not split.
type ReadRequest struct {
	Function modbus.FunctionCode
	Address  uint16
	Quantity uint16
}

// ReadResult is the outcome of a read: the transaction as it happened and
// either the values or the error. Bits is set for coils and discrete
// inputs, Registers for holding and input registers.
type ReadResult struct {
	Request   ReadRequest
	Bits      []bool
	Registers []uint16
	Result    client.Result
	// Err is the *client.TransactionError of a read that failed after it
	// was handed to the client: not connected, timeout, exception
	// response, protocol error, cancelled.
	Err error
	// HistoryID is the sequence number of the read's history entry.
	HistoryID uint64
}

// Read runs one read on the connection id of owner. The returned error
// covers only what prevented the read from reaching the client: an
// unknown connection, an ended session or an invalid request, which is
// never sent. Everything that happened afterwards is in the ReadResult.
//
// The read waits for its turn on the connection (ADR 0002) under ctx: if
// ctx ends while it waits, it is not sent.
func (m *Manager) Read(ctx context.Context, owner, id string, req ReadRequest) (ReadResult, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return ReadResult{}, err
	}
	if err := validateRead(req); err != nil {
		return ReadResult{}, err
	}
	res := ReadResult{Request: req}
	start := m.now()
	switch req.Function {
	case modbus.ReadCoils:
		r, err := c.current().ReadCoils(ctx, req.Address, req.Quantity)
		res.Bits, res.Result, res.Err = r.Values, r.Result, err
	case modbus.ReadDiscreteInputs:
		r, err := c.current().ReadDiscreteInputs(ctx, req.Address, req.Quantity)
		res.Bits, res.Result, res.Err = r.Values, r.Result, err
	case modbus.ReadHoldingRegisters:
		r, err := c.current().ReadHoldingRegisters(ctx, req.Address, req.Quantity)
		res.Registers, res.Result, res.Err = r.Values, r.Result, err
	case modbus.ReadInputRegisters:
		r, err := c.current().ReadInputRegisters(ctx, req.Address, req.Quantity)
		res.Registers, res.Result, res.Err = r.Values, r.Result, err
	}
	x, _ := exchanges(res.Result)
	res.HistoryID = c.record(HistoryEntry{
		Kind: OpRead, At: start, Duration: m.now().Sub(start),
		Function: req.Function, Address: req.Address, Quantity: req.Quantity,
		Transactions: x, Err: res.Err,
	})
	return res, nil
}

// validateRead applies the limits of package modbus before anything is
// handed to the client, so that an invalid request is a ValidationError.
func validateRead(req ReadRequest) error {
	if _, ok := readFunctions[req.Function]; !ok {
		return invalid("functionCode", "0x%02X is not a supported read function code; use 0x01, 0x02, 0x03 or 0x04", byte(req.Function))
	}
	if err := modbus.ReadRequest(req).Validate(); err != nil {
		return requestError(err)
	}
	return nil
}

var readFunctions = map[modbus.FunctionCode]bool{
	modbus.ReadCoils:            true,
	modbus.ReadDiscreteInputs:   true,
	modbus.ReadHoldingRegisters: true,
	modbus.ReadInputRegisters:   true,
}

// requestError turns a request error of package modbus into a
// ValidationError of the field it concerns.
func requestError(err error) error {
	field := "quantity"
	if errors.Is(err, modbus.ErrAddressRange) {
		field = "address"
	}
	return &ValidationError{Field: field, Detail: err.Error()}
}

// WriteRequest writes values from the zero-based Address with one of the
// write function codes 0x05, 0x06, 0x0F and 0x10 (APP §6.5, §6.6, §6.11,
// §6.12). Coils carries the values for 0x05 and 0x0F, Registers those for
// 0x06 and 0x10; 0x05 and 0x06 take exactly one value.
type WriteRequest struct {
	// RequestID identifies the user action that caused the write (ADR
	// 0003): 1–64 letters, digits, '-' and '_'. The client generates it;
	// a repeated identifier returns the recorded outcome.
	RequestID string
	Function  modbus.FunctionCode
	Address   uint16
	Coils     []bool
	Registers []uint16
}

// MaxRequestIDLength is the longest request identifier accepted.
const MaxRequestIDLength = 64

// equal reports whether r and o describe the same write.
func (r WriteRequest) equal(o WriteRequest) bool {
	return r.RequestID == o.RequestID && r.Function == o.Function && r.Address == o.Address &&
		slices.Equal(r.Coils, o.Coils) && slices.Equal(r.Registers, o.Registers)
}

func (r WriteRequest) clone() WriteRequest {
	r.Coils = slices.Clone(r.Coils)
	r.Registers = slices.Clone(r.Registers)
	return r
}

// count returns the number of values written.
func (r WriteRequest) count() int { return len(r.Coils) + len(r.Registers) }

// WriteResult is the outcome of a write attempt; it is also the write
// journal entry of that attempt.
type WriteResult struct {
	Request WriteRequest
	// At is when the attempt was handed to the client.
	At      time.Time
	Outcome client.WriteOutcome
	Result  client.Result
	// Err is the *client.TransactionError of every outcome except
	// confirmed.
	Err error
	// Replayed reports that this is the recorded outcome of an earlier
	// write with the same request identifier; nothing was sent now.
	Replayed bool
	// HistoryID is the sequence number of the write's history entry; a
	// replay carries that of the write it repeats.
	HistoryID uint64
}

// JournalEntry is one write attempt in a connection's write journal.
type JournalEntry = WriteResult

// Write runs one write on the connection id of owner, at most once.
//
// The returned error covers what prevented the write from reaching the
// client, and nothing was sent in those cases: an unknown connection, an
// ended session, an invalid request, a connection in read-only mode
// (ErrReadOnly), a request identifier used before for a different write
// (ErrRequestIDReused) or for a write still running (ErrWriteInProgress).
// Everything else, including a write that could not be sent because the
// connection is down, is an outcome in the WriteResult and is recorded in
// the write journal.
//
// A request identifier seen before for the same write returns the
// recorded result with Replayed set, also if the connection has become
// read-only since, and sends nothing (ADR 0003).
func (m *Manager) Write(ctx context.Context, owner, id string, req WriteRequest) (WriteResult, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return WriteResult{}, err
	}
	if err := validateWrite(req); err != nil {
		return WriteResult{}, err
	}

	c.mu.Lock()
	if w, ok := c.writes[req.RequestID]; ok {
		c.mu.Unlock()
		if !w.req.equal(req) {
			return WriteResult{}, ErrRequestIDReused
		}
		select {
		case <-w.done:
			res := w.result
			res.Replayed = true
			m.logger.Info("modbus write replayed", "connection", id, "requestId", req.RequestID, "outcome", res.Outcome.String())
			return res, nil
		default:
			return WriteResult{}, ErrWriteInProgress
		}
	}
	if c.writeMode != WritesEnabled {
		c.mu.Unlock()
		m.logger.Warn("modbus write refused: connection is read-only", writeAttrs(id, req)...)
		return WriteResult{}, ErrReadOnly
	}
	w := &pendingWrite{req: req.clone(), done: make(chan struct{})}
	c.writes[req.RequestID] = w
	// The client is taken together with the write mode: a settings change
	// replaces both under this lock, so a write allowed for one endpoint
	// never goes to another (UpdateSettings, ADR 0003).
	cl := c.client
	c.mu.Unlock()

	res := WriteResult{Request: w.req, At: m.now()}
	var r client.WriteResult
	switch req.Function {
	case modbus.WriteSingleCoil:
		r, err = cl.WriteSingleCoil(ctx, req.Address, req.Coils[0])
	case modbus.WriteSingleRegister:
		r, err = cl.WriteSingleRegister(ctx, req.Address, req.Registers[0])
	case modbus.WriteMultipleCoils:
		r, err = cl.WriteMultipleCoils(ctx, req.Address, req.Coils)
	case modbus.WriteMultipleRegisters:
		r, err = cl.WriteMultipleRegisters(ctx, req.Address, req.Registers)
	}
	res.Outcome, res.Result, res.Err = r.Outcome, r.Result, err
	x, _ := exchanges(res.Result)

	c.mu.Lock()
	res.HistoryID = c.recordLocked(HistoryEntry{
		Kind: OpWrite, At: res.At, Duration: m.now().Sub(res.At),
		Function: req.Function, Address: req.Address, Quantity: uint16(req.count()),
		Outcome: res.Outcome, Transactions: x, Err: res.Err,
	})
	w.result = res
	close(w.done)
	c.journalLocked(res)
	c.mu.Unlock()

	attrs := append(writeAttrs(id, req), "outcome", res.Outcome.String())
	if err != nil {
		attrs = append(attrs, "error", err)
	}
	m.logger.Info("modbus write", attrs...)
	return res, nil
}

// journalLocked appends res to the journal; the caller holds c.mu. When
// the journal is full, the oldest entry is dropped together with the
// record of its request identifier.
func (c *Connection) journalLocked(res WriteResult) {
	if len(c.journal) >= c.limits.JournalSize {
		oldest := c.journal[0]
		c.journal = slices.Delete(c.journal, 0, 1)
		delete(c.writes, oldest.Request.RequestID)
	}
	c.journal = append(c.journal, res)
}

// maxLoggedValues bounds the values written to the log per write; the
// journal keeps all of them.
const maxLoggedValues = 16

// writeAttrs describes a write for the log: target and values.
func writeAttrs(id string, req WriteRequest) []any {
	attrs := []any{"connection", id, "requestId", req.RequestID, "function", byte(req.Function), "address", req.Address, "count", req.count()}
	switch {
	case req.Coils != nil:
		attrs = append(attrs, "coils", req.Coils[:min(len(req.Coils), maxLoggedValues)])
	case req.Registers != nil:
		attrs = append(attrs, "registers", req.Registers[:min(len(req.Registers), maxLoggedValues)])
	}
	return attrs
}

// validateWrite checks a write request completely before anything is
// handed to the client.
func validateWrite(req WriteRequest) error {
	if err := validateRequestID(req.RequestID); err != nil {
		return err
	}
	var enc interface{ Validate() error }
	switch req.Function {
	case modbus.WriteSingleCoil, modbus.WriteMultipleCoils:
		if req.Registers != nil {
			return invalid("registers", "function code 0x%02X writes coils; send the values as coils", byte(req.Function))
		}
		if len(req.Coils) == 0 {
			return invalid("coils", "at least one value is required")
		}
		enc = modbus.WriteMultipleCoilsRequest{Address: req.Address, Values: req.Coils}
	case modbus.WriteSingleRegister, modbus.WriteMultipleRegisters:
		if req.Coils != nil {
			return invalid("coils", "function code 0x%02X writes holding registers; send the values as registers", byte(req.Function))
		}
		if len(req.Registers) == 0 {
			return invalid("registers", "at least one value is required")
		}
		enc = modbus.WriteMultipleRegistersRequest{Address: req.Address, Values: req.Registers}
	default:
		return invalid("functionCode", "0x%02X is not a supported write function code; use 0x05, 0x06, 0x0F or 0x10", byte(req.Function))
	}
	if req.Function == modbus.WriteSingleCoil || req.Function == modbus.WriteSingleRegister {
		if n := req.count(); n != 1 {
			field := "coils"
			if req.Function == modbus.WriteSingleRegister {
				field = "registers"
			}
			return invalid(field, "function code 0x%02X writes exactly one value, got %d", byte(req.Function), n)
		}
		return nil
	}
	if err := enc.Validate(); err != nil {
		field := "coils"
		if req.Function == modbus.WriteMultipleRegisters {
			field = "registers"
		}
		if errors.Is(err, modbus.ErrAddressRange) {
			field = "address"
		}
		return &ValidationError{Field: field, Detail: err.Error()}
	}
	return nil
}

func validateRequestID(id string) error {
	if id == "" || len(id) > MaxRequestIDLength {
		return invalid("requestId", "must have 1 to %d characters", MaxRequestIDLength)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c != '-' && c != '_' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return invalid("requestId", "may contain only letters, digits, '-' and '_'")
		}
	}
	return nil
}

// Journal returns the write journal of the connection id of owner, oldest
// entry first.
func (m *Manager) Journal(owner, id string) ([]JournalEntry, error) {
	c, err := m.lookup(owner, id)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.journal), nil
}
