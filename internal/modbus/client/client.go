// Package client is the Modbus TCP client for one server endpoint: it
// establishes and supervises the TCP connection and runs transactions on it.
// The normative source is the MODBUS Messaging on TCP/IP Implementation
// Guide V1.0b, cited as "TCP §4.4.1"; the rules Modbusly follows are listed
// in docs/compliance.md §8.
//
// # Lifecycle
//
// A Client starts disconnected. Connect establishes one TCP connection,
// which stays open across transactions (TCP §4.2.1.1 rule 2) until Close is
// called or the connection is lost: closed by the server, broken by a
// network error, or abandoned because the server sent bytes that cannot be
// split into frames. Reconnecting is always explicit: Connect may be called
// again after Close or after a loss.
//
// # Transactions
//
// Do sends one request and waits for its response. A Client is safe for
// concurrent use, but it never has more than one transaction outstanding
// (ADR 0002): concurrent callers queue and are served one after another.
// Each request gets the next transaction identifier of a 16-bit counter that
// wraps from 0xFFFF to 0; a response is matched by that identifier, and one
// that matches no pending transaction is discarded (TCP §4.4.1.3).
//
// Nothing is ever sent again automatically: not after a timeout, not after a
// connection loss, not after a reconnect (ADR 0003). An error from Do says
// whether the request may have reached the network (TransactionError.Sent),
// which is what decides between "not sent" and "unknown" for a write. The
// typed write methods report this as a WriteOutcome.
//
// # Goroutines
//
// Each connection has one reader goroutine. It waits for frames without a
// deadline, because an idle connection is normal, but once the first byte of
// a frame has arrived the rest must follow within the response timeout. It
// ends when the connection ends, and Close waits for it. Response timeouts
// run as timers. No other goroutine is started.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
)

// Errors of the connection lifecycle and of transactions. Errors returned
// by Do are *TransactionError and unwrap to one of these, to a context
// error, or to a *modbus.ProtocolError.
var (
	// ErrNotConnected means a request was not sent because the client is
	// not connected, or because the connection ended while the request
	// was queued.
	ErrNotConnected = errors.New("client: not connected")
	// ErrAlreadyConnected means Connect was called while connecting or
	// connected.
	ErrAlreadyConnected = errors.New("client: already connected or connecting")
	// ErrConnectTimeout means the TCP connection was not established
	// within Config.DialTimeout.
	ErrConnectTimeout = errors.New("client: connect timeout")
	// ErrClosed means Close ended the connection, or the connection
	// attempt, that an operation was using.
	ErrClosed = errors.New("client: closed")
	// ErrConnectionLost means the connection ended without Close while a
	// transaction was outstanding. The error also wraps the cause.
	ErrConnectionLost = errors.New("client: connection lost")
	// ErrTimeout means no response arrived within Config.ResponseTimeout.
	ErrTimeout = errors.New("client: response timeout")
)

// State is the state of a client's connection (docs/architecture.md,
// "Concurrency and connection model").
type State int

const (
	// StateDisconnected: no connection; initially, after Close, and after
	// a failed connection attempt.
	StateDisconnected State = iota
	// StateConnecting: Connect is establishing the TCP connection.
	StateConnecting
	// StateConnected: the TCP connection is up and requests can be sent.
	StateConnected
	// StateLost: the connection ended without Close; Status.Err says why.
	StateLost
)

func (s State) String() string {
	switch s {
	case StateDisconnected:
		return "disconnected"
	case StateConnecting:
		return "connecting"
	case StateConnected:
		return "connected"
	case StateLost:
		return "lost"
	}
	return fmt.Sprintf("State(%d)", int(s))
}

// Status is a snapshot of a client's connection.
type Status struct {
	State State
	// Responding reports whether the current connection has received a
	// valid response, which may be an exception response. Modbus has no
	// handshake, so a connected server is not known to answer before that.
	Responding bool
	// Err says why the connection was lost (StateLost) or why the last
	// connection attempt failed (StateDisconnected); nil otherwise.
	Err error
	// Discarded counts the responses, since the client was created, that
	// matched no pending transaction and were dropped (TCP §4.4.1.3), for
	// example responses that arrived after their transaction timed out.
	Discarded uint64
}

// Client is a Modbus TCP client for one server endpoint. Create it with New.
type Client struct {
	cfg  Config
	dial func(ctx context.Context, network, address string) (net.Conn, error)

	// slot is held by the one outstanding transaction (ADR 0002): Do fills
	// it before sending, and whoever completes the transaction empties it.
	slot chan struct{}

	mu         sync.Mutex
	state      State
	responding bool
	err        error
	discarded  uint64
	changed    chan struct{} // closed and replaced on every Status change
	attempt    *attempt      // the running Connect, if any
	link       *link         // the current connection, if any
	readerDone chan struct{} // reader of the most recent connection
	pending    *transaction
	nextID     uint16

	// testHookQueued, if set, is called when Do starts waiting for the
	// slot. Tests set it before the first call; it is nil otherwise.
	testHookQueued func()
}

// attempt is one call of Connect; Close cancels it.
type attempt struct {
	cancel context.CancelFunc
}

// link is one TCP connection. It ends exactly once, with its socket closed.
type link struct {
	conn       net.Conn
	readerDone chan struct{}
	ended      bool // guarded by Client.mu
}

// New returns a disconnected client for cfg. Zero timeouts take their
// defaults; an invalid configuration is reported as an error wrapping
// ErrConfig.
func New(cfg Config) (*Client, error) {
	cfg = cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &Client{
		cfg:     cfg,
		dial:    newDialer().DialContext,
		slot:    make(chan struct{}, 1),
		changed: make(chan struct{}),
	}, nil
}

// newDialer configures the TCP options recommended by TCP §4.3.2: keep-alive
// with an explicit period, so that half-open connections are detected (TCP
// §4.2.2). TCP_NODELAY is set on the connection after dialing. The timeout
// comes from the context passed to DialContext.
func newDialer() *net.Dialer {
	return &net.Dialer{
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     keepAliveIdle,
			Interval: keepAliveInterval,
			Count:    keepAliveCount,
		},
	}
}

// Config returns the configuration with defaults applied.
func (c *Client) Config() Config { return c.cfg }

// Status returns a snapshot of the connection.
func (c *Client) Status() Status {
	s, _ := c.Watch()
	return s
}

// Watch returns a snapshot of the connection and a channel that is closed
// at the next change of State, Responding or Err.
func (c *Client) Watch() (Status, <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{State: c.state, Responding: c.responding, Err: c.err, Discarded: c.discarded}, c.changed
}

// setState changes the state and notifies watchers. A new state starts
// without a valid response. The caller holds c.mu.
func (c *Client) setState(s State, err error) {
	c.state, c.err, c.responding = s, err, false
	c.notify()
}

// notify wakes every watcher. The caller holds c.mu.
func (c *Client) notify() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// Connect establishes the TCP connection within Config.DialTimeout. It
// sends nothing but the TCP handshake: Modbus has no connection request,
// and Modbusly never probes a server on its own. Connect fails with
// ErrAlreadyConnected unless the client is disconnected or lost, with
// ErrConnectTimeout when the timeout expires, with ErrClosed when Close is
// called meanwhile, and with the context's error when ctx ends first.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	if c.state == StateConnecting || c.state == StateConnected {
		c.mu.Unlock()
		return ErrAlreadyConnected
	}
	dctx, cancel := context.WithTimeout(ctx, c.cfg.DialTimeout)
	defer cancel()
	a := &attempt{cancel: cancel}
	c.attempt = a
	c.setState(StateConnecting, nil)
	prevReader := c.readerDone
	c.mu.Unlock()

	// The reader of a lost connection may still be returning; wait for it,
	// so that at most one reader goroutine exists per client.
	if prevReader != nil {
		<-prevReader
	}
	conn, err := c.dial(dctx, "tcp", c.cfg.Address)
	if err == nil {
		err = configure(conn)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attempt != a {
		// Close has cancelled this attempt and already reported the client
		// as disconnected; a connection that was established anyway is
		// discarded.
		if conn != nil {
			closeQuietly(conn)
		}
		return fmt.Errorf("client: connect to %s: %w", c.cfg.Address, ErrClosed)
	}
	c.attempt = nil
	if err != nil {
		if conn != nil {
			closeQuietly(conn)
		}
		if errors.Is(dctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			err = fmt.Errorf("%w after %v: %w", ErrConnectTimeout, c.cfg.DialTimeout, err)
		}
		err = fmt.Errorf("client: connect to %s: %w", c.cfg.Address, err)
		c.setState(StateDisconnected, err)
		return err
	}
	l := &link{conn: conn, readerDone: make(chan struct{})}
	c.link, c.readerDone = l, l.readerDone
	c.setState(StateConnected, nil)
	go c.read(l)
	return nil
}

// configure sets TCP_NODELAY (TCP §4.3.2), so that each request leaves
// without waiting for the acknowledgement of earlier data. Go enables it by
// default; it is set explicitly because the rule matters here.
func configure(conn net.Conn) error {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return nil
	}
	if err := tcp.SetNoDelay(true); err != nil {
		return fmt.Errorf("set TCP_NODELAY: %w", err)
	}
	return nil
}

// closeQuietly closes a socket that is being abandoned. Its error is
// ignored: the descriptor is released either way, and nothing more is
// written on it that the error could concern.
func closeQuietly(conn net.Conn) { _ = conn.Close() }

// Close ends the connection or cancels a running Connect, and leaves the
// client disconnected. A transaction outstanding at that moment fails with
// ErrClosed; its request has been sent, so its effect is unknown. Close
// returns after the connection's reader goroutine has ended. It is
// idempotent and always returns nil.
func (c *Client) Close() error {
	c.mu.Lock()
	if a := c.attempt; a != nil {
		c.attempt = nil
		a.cancel()
	}
	l, readerDone := c.link, c.readerDone
	c.mu.Unlock()

	if l != nil {
		c.end(l, nil)
	}
	if readerDone != nil {
		<-readerDone
	}

	// The connection may have been lost, or Connect cancelled, just before;
	// either way the client is now disconnected, unless a new Connect has
	// started meanwhile.
	c.mu.Lock()
	if c.link == nil && c.attempt == nil && c.state != StateDisconnected {
		c.setState(StateDisconnected, nil)
	}
	c.mu.Unlock()
	return nil
}

// end ends link l once. A nil cause means Close ended it; otherwise the
// connection is lost for that reason. The outstanding transaction on l, if
// any, fails accordingly.
func (c *Client) end(l *link, cause error) {
	c.mu.Lock()
	if l.ended {
		c.mu.Unlock()
		return
	}
	l.ended = true
	c.link = nil
	if cause == nil {
		c.setState(StateDisconnected, nil)
	} else {
		c.setState(StateLost, cause)
	}
	tx := c.pending
	if tx != nil && tx.link == l {
		c.pending = nil
	} else {
		tx = nil
	}
	c.mu.Unlock()

	closeQuietly(l.conn)
	if tx != nil {
		err := ErrClosed
		if cause != nil {
			err = fmt.Errorf("%w: %w", ErrConnectionLost, cause)
		}
		c.finish(tx, Result{Request: tx.request, SentAt: tx.sentAt}, err)
	}
}

// read is the reader goroutine of link l: it reads frames until the
// connection ends and hands each to deliver. Any read error ends the
// connection; after a framing error the stream cannot be split into frames
// again (docs/architecture.md).
func (c *Client) read(l *link) {
	defer close(l.readerDone)
	r := &frameReader{conn: l.conn, timeout: c.cfg.ResponseTimeout}
	for {
		if err := r.begin(); err != nil {
			c.end(l, err)
			return
		}
		adu, err := mbap.ReadADU(r)
		if err != nil {
			c.end(l, readCause(err, c.cfg.ResponseTimeout))
			return
		}
		c.deliver(l, adu)
	}
}

// readCause describes why reading ended.
func readCause(err error, timeout time.Duration) error {
	switch {
	case errors.Is(err, io.EOF):
		return fmt.Errorf("closed by the server: %w", err)
	case errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Errorf("frame incomplete %v after its first byte: %w", timeout, err)
	}
	return err
}

// frameReader bounds the time one frame may take: once the first byte of a
// frame has arrived, the rest must follow within the response timeout.
// Between frames it waits without a deadline, so an idle connection stays
// open. A server that stops in the middle of a frame leaves a stream that
// cannot be resynchronised, so the deadline ends the connection instead of
// letting every later transaction time out.
type frameReader struct {
	conn    net.Conn
	timeout time.Duration
	started bool
}

// begin prepares for the next frame.
func (r *frameReader) begin() error {
	if !r.started {
		return nil
	}
	r.started = false
	return r.conn.SetReadDeadline(time.Time{})
}

func (r *frameReader) Read(p []byte) (int, error) {
	n, err := r.conn.Read(p)
	if n > 0 && !r.started {
		r.started = true
		if derr := r.conn.SetReadDeadline(time.Now().Add(r.timeout)); derr != nil && err == nil {
			err = derr
		}
	}
	return n, err
}
