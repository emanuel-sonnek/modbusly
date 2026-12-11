package client

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
)

// testTimeout bounds every wait in these tests, so that a bug fails a test
// instead of hanging it. It is far above any timeout the tests exercise.
const testTimeout = 5 * time.Second

// shortTimeout is the response timeout of tests that let a transaction time
// out: the smallest value Config accepts.
const shortTimeout = MinTimeout

// Requests and responses used throughout the tests: read one holding
// register (APP §6.3) and write one register (APP §6.6).
var (
	readRequest   = modbus.PDU{Function: 0x03, Data: []byte{0x00, 0x04, 0x00, 0x01}}
	readResponse  = []byte{0x03, 0x02, 0x12, 0x34}
	writeRequest  = modbus.PDU{Function: 0x06, Data: []byte{0x00, 0x01, 0x00, 0x03}}
	writeResponse = []byte{0x06, 0x00, 0x01, 0x00, 0x03}
)

// testServer is a scripted Modbus TCP server on a loopback port. It is not
// a Modbus implementation: tests play the server through the peers it
// accepts, which lets them send valid, late, mismatched and malformed
// responses, stall, or close the connection at any point. Interoperability
// with real servers is tested separately.
type testServer struct {
	ln    net.Listener
	peers chan *peer
	wg    sync.WaitGroup
}

// newServer starts a test server; it and every accepted connection are
// closed when the test ends.
func newServer(t *testing.T) *testServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &testServer{ln: ln, peers: make(chan *peer, 16)}
	done := make(chan struct{})
	var mu sync.Mutex
	var conns []net.Conn
	s.wg.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			select {
			case s.peers <- &peer{t: t, conn: conn}:
			case <-done:
				return
			}
		}
	})
	t.Cleanup(func() {
		close(done)
		ln.Close()
		s.wg.Wait()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			conn.Close()
		}
	})
	return s
}

func (s *testServer) addr() string { return s.ln.Addr().String() }

// accept returns the next connection the server accepted.
func (s *testServer) accept(t *testing.T) *peer {
	t.Helper()
	select {
	case p := <-s.peers:
		return p
	case <-time.After(testTimeout):
		t.Fatal("server accepted no connection")
		return nil
	}
}

// peer is the server side of one connection. Its methods call t.Fatal, so
// they are used from the test goroutine only.
type peer struct {
	t    *testing.T
	conn net.Conn
}

// readADU reads the next request ADU.
func (p *peer) readADU() mbap.ADU {
	p.t.Helper()
	if err := p.conn.SetReadDeadline(time.Now().Add(testTimeout)); err != nil {
		p.t.Fatalf("server: set deadline: %v", err)
	}
	adu, err := mbap.ReadADU(p.conn)
	if err != nil {
		p.t.Fatalf("server: read request: %v", err)
	}
	return adu
}

// readRaw reads exactly n bytes.
func (p *peer) readRaw(n int) []byte {
	p.t.Helper()
	if err := p.conn.SetReadDeadline(time.Now().Add(testTimeout)); err != nil {
		p.t.Fatalf("server: set deadline: %v", err)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(p.conn, b); err != nil {
		p.t.Fatalf("server: read %d bytes: %v", n, err)
	}
	return b
}

// reply answers req with pdu, copying its identifiers as a server must
// (TCP §3.1.3).
func (p *peer) reply(req mbap.ADU, pdu []byte) {
	p.t.Helper()
	p.send(mbap.ADU{TransactionID: req.TransactionID, UnitID: req.UnitID, PDU: pdu})
}

// send writes an arbitrary well-formed ADU.
func (p *peer) send(a mbap.ADU) {
	p.t.Helper()
	if err := mbap.WriteADU(p.conn, a); err != nil {
		p.t.Fatalf("server: write response: %v", err)
	}
}

// writeRaw writes bytes that need not form a valid frame.
func (p *peer) writeRaw(b []byte) {
	p.t.Helper()
	if _, err := p.conn.Write(b); err != nil {
		p.t.Fatalf("server: write: %v", err)
	}
}

func (p *peer) close() {
	p.t.Helper()
	if err := p.conn.Close(); err != nil {
		p.t.Fatalf("server: close: %v", err)
	}
}

// expectClosed asserts that the client closes the connection without
// sending another byte. A reset counts as closed: a client that closes
// while bytes it has not read are buffered, as after a framing error, makes
// TCP send RST instead of FIN.
func (p *peer) expectClosed() {
	p.t.Helper()
	if err := p.conn.SetReadDeadline(time.Now().Add(testTimeout)); err != nil {
		p.t.Fatalf("server: set deadline: %v", err)
	}
	b, err := io.ReadAll(p.conn)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		p.t.Fatalf("server: client did not close the connection")
	}
	if len(b) != 0 {
		p.t.Fatalf("server: client sent % X before closing, want nothing", b)
	}
}

// serveEcho answers every request on p until the connection ends: a read
// request [03, hi, lo, …] gets [03, 02, hi, lo], so each caller can tell its
// own response from others. Transaction identifiers must arrive in sequence,
// starting with first, or with any value if first is negative. A read error
// ends it silently, because the client may close or reset the connection at
// any time. Problems are reported with t.Errorf, which, unlike the other
// peer methods, is safe in a goroutine; callers wait for serveEcho to
// return before the test ends.
func (p *peer) serveEcho(first int) {
	next := first
	for {
		adu, err := mbap.ReadADU(p.conn)
		if err != nil {
			return
		}
		if next >= 0 && int(adu.TransactionID) != next {
			p.t.Errorf("echo server: transaction identifier 0x%04X, want 0x%04X", adu.TransactionID, next)
		}
		next = int(adu.TransactionID + 1)
		if len(adu.PDU) < 3 {
			p.t.Errorf("echo server: request PDU % X too short", adu.PDU)
			return
		}
		resp := mbap.ADU{TransactionID: adu.TransactionID, UnitID: adu.UnitID, PDU: []byte{0x03, 0x02, adu.PDU[1], adu.PDU[2]}}
		if err := mbap.WriteADU(p.conn, resp); err != nil {
			return
		}
	}
}

// expectSilence asserts that the client sends nothing for d. It can miss a
// frame that arrives later, but it never fails a correct client; it is the
// only way to observe that something is not sent.
func (p *peer) expectSilence(d time.Duration) {
	p.t.Helper()
	if err := p.conn.SetReadDeadline(time.Now().Add(d)); err != nil {
		p.t.Fatalf("server: set deadline: %v", err)
	}
	var b [1]byte
	n, err := p.conn.Read(b[:])
	if n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		p.t.Fatalf("server: read %d bytes, error %v; want nothing sent", n, err)
	}
}

// queueSignals makes c report each call of Do that starts waiting for the
// slot. Call it before the first Do.
func queueSignals(c *Client) <-chan struct{} {
	ch := make(chan struct{}, 64)
	c.testHookQueued = func() { ch <- struct{}{} }
	return ch
}

// waitQueued waits until n calls of Do have reached the queue.
func waitQueued(t *testing.T, queued <-chan struct{}, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-queued:
		case <-time.After(testTimeout):
			t.Fatalf("%d calls of Do queued, want %d", i, n)
		}
	}
}

// newClient returns a client for addr with the given response timeout;
// the client is closed when the test ends.
func newClient(t *testing.T, addr string, responseTimeout time.Duration) *Client {
	t.Helper()
	c, err := New(Config{Address: addr, UnitID: DefaultUnitID, ResponseTimeout: responseTimeout})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// connected returns a client connected to a new test server, and the
// server's side of the connection.
func connected(t *testing.T, responseTimeout time.Duration) (*Client, *peer) {
	t.Helper()
	s := newServer(t)
	c := newClient(t, s.addr(), responseTimeout)
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c, s.accept(t)
}

type doResult struct {
	r   Result
	err error
}

// goDo runs c.Do in a goroutine, so that the test goroutine can play the
// server meanwhile.
func goDo(ctx context.Context, c *Client, req modbus.PDU) <-chan doResult {
	ch := make(chan doResult, 1)
	go func() {
		r, err := c.Do(ctx, req)
		ch <- doResult{r, err}
	}()
	return ch
}

func wait(t *testing.T, ch <-chan doResult) doResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(testTimeout):
		t.Fatal("Do did not return")
		return doResult{}
	}
}

// waitState waits until c reaches state s and returns that status.
func waitState(t *testing.T, c *Client, s State) Status {
	t.Helper()
	timeout := time.After(testTimeout)
	for {
		st, changed := c.Watch()
		if st.State == s {
			return st
		}
		select {
		case <-changed:
		case <-timeout:
			t.Fatalf("state = %v, want %v", st.State, s)
		}
	}
}

// wantTxError asserts that err is a *TransactionError with the given Sent
// flag that matches every target with errors.Is.
func wantTxError(t *testing.T, err error, sent bool, targets ...error) *TransactionError {
	t.Helper()
	var te *TransactionError
	if !errors.As(err, &te) {
		t.Fatalf("error = %v (%T), want *TransactionError", err, err)
	}
	if te.Sent != sent {
		t.Errorf("Sent = %v, want %v (error: %v)", te.Sent, sent, err)
	}
	for _, target := range targets {
		if !errors.Is(err, target) {
			t.Errorf("error = %v, want it to match %v", err, target)
		}
	}
	return te
}
