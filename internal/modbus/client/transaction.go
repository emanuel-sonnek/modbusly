package client

import (
	"context"
	"fmt"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
)

// Result is one transaction as it happened on the wire.
type Result struct {
	// Request is the ADU that was sent, or would have been sent.
	Request mbap.ADU
	// Response is the ADU matched to the request; empty if none arrived.
	Response mbap.ADU
	// PDU is the parsed response PDU. An exception response is a valid
	// response (a positive confirmation, TCP §4.4.1.3); its function code
	// has the exception flag set.
	PDU modbus.PDU
	// SentAt is when the request was handed to TCP; zero if it was not.
	SentAt time.Time
	// ReceivedAt is when the response was read; zero if none arrived.
	ReceivedAt time.Time
	// Deviations lists the ways the response differs from the
	// specification without preventing its use.
	Deviations []modbus.ProtocolDeviation
}

// RoundTrip returns the time from sending the request to reading its
// response, or 0 if either did not happen. Its resolution is that of the
// monotonic clock: where the clock is coarse (Windows), a very fast exchange
// can measure 0 although it took place.
func (r Result) RoundTrip() time.Duration {
	if r.SentAt.IsZero() || r.ReceivedAt.IsZero() {
		return 0
	}
	return r.ReceivedAt.Sub(r.SentAt)
}

// TransactionError is the error type of Do. Sent reports whether the request
// may have reached the server, which decides what a caller may conclude:
//
//   - Sent is false: nothing was written; the server cannot have acted on
//     the request.
//   - Sent is true: the request was handed to TCP, completely or in part.
//     Without a valid response the server may or may not have acted on it,
//     so for a write the outcome is unknown.
type TransactionError struct {
	Sent bool
	// TransactionID is the identifier of the sent request; meaningful only
	// if Sent is true.
	TransactionID uint16
	Err           error
}

func (e *TransactionError) Error() string {
	if !e.Sent {
		return "modbus transaction (not sent): " + e.Err.Error()
	}
	return fmt.Sprintf("modbus transaction 0x%04X (sent): %v", e.TransactionID, e.Err)
}

func (e *TransactionError) Unwrap() error { return e.Err }

// transaction is the pending transaction of a client.
type transaction struct {
	link     *link
	request  mbap.ADU
	function modbus.FunctionCode
	sentAt   time.Time
	timer    *time.Timer
	done     chan outcome // buffered: receives exactly one outcome
}

type outcome struct {
	result Result
	err    error
}

// Do sends req as one transaction and returns the matched response.
//
// The request waits until no other transaction is outstanding (ADR 0002).
// While it waits, it is abandoned unsent if ctx ends or the connection
// ends; it is never sent on a later connection. Once sent, its response must arrive within Config.ResponseTimeout.
//
// If ctx ends after the request was sent, Do returns at once with Sent set,
// but the transaction stays outstanding until its response arrives or its
// response timeout expires, and the next request waits until then. That
// way the transaction identifier is never reused early, and a late response
// is still recognised as late rather than mistaken for the next answer.
//
// A response with a different function code than the request (other than
// the request code plus 0x80, an exception response) or with an invalid PDU
// is a *modbus.ProtocolError; the connection stays open because the
// framing is intact (TCP §4.4.1.3). The Result is returned along with such
// errors, so that the raw response can be shown.
//
// Do never sends a request twice. Every error is a *TransactionError.
func (c *Client) Do(ctx context.Context, req modbus.PDU) (Result, error) {
	if err := req.ValidateRequest(); err != nil {
		return Result{}, &TransactionError{Err: err}
	}
	// A copy, so that the caller may reuse req.Data while the request is
	// still outstanding.
	pdu, err := req.MarshalBinary()
	if err != nil {
		return Result{}, &TransactionError{Err: err}
	}

	c.mu.Lock()
	l := c.link
	c.mu.Unlock()
	if l == nil {
		return Result{}, &TransactionError{Err: ErrNotConnected}
	}

	if c.testHookQueued != nil {
		c.testHookQueued()
	}
	// When the connection ends, the transaction holding the slot fails and
	// frees it; the waiters then fail one by one at the check of l.ended.
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		return Result{}, &TransactionError{Err: ctx.Err()}
	}
	// select picks at random among ready cases; a context that has ended
	// always wins over sending.
	if err := ctx.Err(); err != nil {
		<-c.slot
		return Result{}, &TransactionError{Err: err}
	}

	deadline := time.Now().Add(c.cfg.ResponseTimeout)
	if err := l.conn.SetWriteDeadline(deadline); err != nil {
		// Nothing has been written, but a socket whose writes cannot be
		// bounded must not be used.
		<-c.slot
		c.end(l, fmt.Errorf("set write deadline: %w", err))
		return Result{}, &TransactionError{Err: fmt.Errorf("%w: %w", ErrNotConnected, err)}
	}

	c.mu.Lock()
	if l.ended {
		// Also when the connection ended just after the deadline was set:
		// a request is never moved to a later connection.
		c.mu.Unlock()
		<-c.slot
		return Result{}, &TransactionError{Err: ErrNotConnected}
	}
	tx := &transaction{
		link:     l,
		request:  mbap.ADU{TransactionID: c.nextID, UnitID: c.cfg.UnitID, PDU: pdu},
		function: req.Function,
		sentAt:   time.Now(),
		done:     make(chan outcome, 1),
	}
	c.nextID++ // wraps from 0xFFFF to 0
	c.pending = tx
	tx.timer = time.AfterFunc(time.Until(deadline), func() { c.expire(tx) })
	c.mu.Unlock()

	// From here the transaction owns the slot; finish releases it.
	if err := mbap.WriteADU(l.conn, tx.request); err != nil {
		// Part of the frame may have been written, so the server's view of
		// the stream is unknown: the connection cannot be used any more.
		c.end(l, fmt.Errorf("write request: %w", err))
	}

	select {
	case out := <-tx.done:
		return tx.result(out)
	case <-ctx.Done():
		// A response that is already there wins over the context.
		select {
		case out := <-tx.done:
			return tx.result(out)
		default:
		}
		return tx.result(outcome{result: Result{Request: tx.request, SentAt: tx.sentAt}, err: ctx.Err()})
	}
}

// result converts the outcome of the sent transaction tx into the results
// of Do.
func (tx *transaction) result(out outcome) (Result, error) {
	if out.err != nil {
		return out.result, &TransactionError{Sent: true, TransactionID: tx.request.TransactionID, Err: out.err}
	}
	return out.result, nil
}

// finish completes tx with its result and frees the slot for the next
// request. Only the goroutine that removed tx from c.pending calls it, so it
// runs exactly once per transaction.
func (c *Client) finish(tx *transaction, r Result, err error) {
	tx.timer.Stop()
	tx.done <- outcome{result: r, err: err}
	<-c.slot
}

// expire fails tx when its response timeout has passed. The connection
// stays open: a missing response does not break the framing, and a late
// response is discarded by its transaction identifier.
func (c *Client) expire(tx *transaction) {
	c.mu.Lock()
	if c.pending != tx {
		c.mu.Unlock()
		return
	}
	c.pending = nil
	c.mu.Unlock()
	c.finish(tx, Result{Request: tx.request, SentAt: tx.sentAt},
		fmt.Errorf("%w: no response within %v", ErrTimeout, c.cfg.ResponseTimeout))
}

// deliver matches a received ADU to the pending transaction (TCP §4.4.1.3):
// a transaction identifier that refers to no pending transaction means the
// response is discarded.
func (c *Client) deliver(l *link, adu mbap.ADU) {
	received := time.Now()
	c.mu.Lock()
	tx := c.pending
	if tx == nil || tx.link != l || tx.request.TransactionID != adu.TransactionID {
		c.discarded++
		c.mu.Unlock()
		return
	}
	c.pending = nil
	c.mu.Unlock()

	r := Result{Request: tx.request, Response: adu, SentAt: tx.sentAt, ReceivedAt: received}
	pdu, err := modbus.ParseResponse(adu.PDU)
	if err == nil {
		err = checkFunction(tx.function, pdu.Function)
	}
	if err == nil {
		r.PDU = pdu
		r.Deviations = deviations(tx.request, adu)
		c.mu.Lock()
		if c.link == l && !c.responding {
			c.responding = true
			c.notify()
		}
		c.mu.Unlock()
	}
	c.finish(tx, r, err)
}

// checkFunction verifies that a response answers a request with function
// code req: with the same code, or with the code plus 0x80 for an exception
// response (TCP §4.4.1.3, APP §7). Anything else is a negative
// confirmation.
func checkFunction(req, resp modbus.FunctionCode) error {
	if resp == req || resp == req|0x80 {
		return nil
	}
	return &modbus.ProtocolError{
		Kind:   modbus.ErrFunctionCode,
		Field:  "function code",
		Detail: fmt.Sprintf("0x%02X does not answer request 0x%02X (want 0x%02X or 0x%02X)", byte(resp), byte(req), byte(req), byte(req|0x80)),
		Spec:   "TCP §4.4.1.3, APP §7",
	}
}

// deviations lists the protocol deviations of a matched response. The unit
// identifier must be copied by the server (TCP §3.1.3); a different one is
// still accepted, because for a directly connected server the field is not
// significant and must be discarded (TCP §4.4.1.3).
func deviations(req, resp mbap.ADU) []modbus.ProtocolDeviation {
	if req.UnitID == resp.UnitID {
		return nil
	}
	return []modbus.ProtocolDeviation{{
		Field:  "MBAP unit identifier",
		Detail: fmt.Sprintf("0x%02X, request 0x%02X", resp.UnitID, req.UnitID),
		Spec:   "TCP §3.1.3, §4.4.1.3",
	}}
}
