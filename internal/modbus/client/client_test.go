package client

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
)

// blockingDial replaces the dialer of c with one that never connects: it
// reports each call on started and returns when its context ends.
func blockingDial(c *Client) (started <-chan struct{}) {
	ch := make(chan struct{}, 1)
	c.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		ch <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return ch
}

func goConnect(ctx context.Context, c *Client) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- c.Connect(ctx) }()
	return ch
}

func waitErr(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(testTimeout):
		t.Fatal("Connect did not return")
		return nil
	}
}

func TestClient_startsDisconnected(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", 0)
	if got := c.Status(); got != (Status{State: StateDisconnected}) {
		t.Errorf("Status() = %+v, want disconnected without error", got)
	}
}

func TestState_String(t *testing.T) {
	for s, want := range map[State]string{
		StateDisconnected: "disconnected", StateConnecting: "connecting",
		StateConnected: "connected", StateLost: "lost", State(9): "State(9)",
	} {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}

func TestConnect(t *testing.T) {
	t.Run("connects without sending anything", func(t *testing.T) {
		c, p := connected(t, 0)
		if got := c.Status(); got != (Status{State: StateConnected}) {
			t.Errorf("Status() = %+v, want connected, not yet responding", got)
		}
		if err := c.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		p.expectClosed()
	})
	t.Run("while connected fails and keeps the connection", func(t *testing.T) {
		c, p := connected(t, 0)
		if err := c.Connect(context.Background()); !errors.Is(err, ErrAlreadyConnected) {
			t.Errorf("second Connect error = %v, want ErrAlreadyConnected", err)
		}
		done := goDo(context.Background(), c, readRequest)
		p.reply(p.readADU(), readResponse)
		if res := wait(t, done); res.err != nil {
			t.Errorf("Do after second Connect: %v", res.err)
		}
	})
	t.Run("while connecting fails", func(t *testing.T) {
		c := newClient(t, "127.0.0.1:502", 0)
		started := blockingDial(c)
		first := goConnect(context.Background(), c)
		<-started
		if err := c.Connect(context.Background()); !errors.Is(err, ErrAlreadyConnected) {
			t.Errorf("second Connect error = %v, want ErrAlreadyConnected", err)
		}
		c.Close()
		waitErr(t, first)
	})
	t.Run("refused connection leaves the client disconnected with the cause", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := ln.Addr().String()
		ln.Close()
		c := newClient(t, addr, 0)
		err = c.Connect(context.Background())
		if err == nil {
			t.Fatal("Connect to a closed port succeeded")
		}
		if st := c.Status(); st.State != StateDisconnected || st.Err == nil || st.Err.Error() != err.Error() {
			t.Errorf("Status() = %+v, want disconnected with Err = %v", st, err)
		}
	})
}

func TestConnect_dialTimeout(t *testing.T) {
	c, err := New(Config{Address: "192.0.2.1:502", DialTimeout: MinTimeout})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	blockingDial(c)
	start := time.Now()
	err = c.Connect(context.Background())
	elapsed := time.Since(start)

	if !errors.Is(err, ErrConnectTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Connect error = %v, want ErrConnectTimeout", err)
	}
	if elapsed < MinTimeout || elapsed > MinTimeout+time.Second {
		t.Errorf("Connect returned after %v, want about %v", elapsed, MinTimeout)
	}
	if st := c.Status(); st.State != StateDisconnected || !errors.Is(st.Err, ErrConnectTimeout) {
		t.Errorf("Status() = %+v, want disconnected with ErrConnectTimeout", st)
	}
}

func TestConnect_contextEndsFirst(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", 0)
	started := blockingDial(c)
	ctx, cancel := context.WithCancel(context.Background())
	done := goConnect(ctx, c)
	<-started
	cancel()
	err := waitErr(t, done)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrConnectTimeout) {
		t.Errorf("Connect error = %v, want context.Canceled and no connect timeout", err)
	}
	if st := c.Status(); st.State != StateDisconnected {
		t.Errorf("state = %v, want disconnected", st.State)
	}
}

func TestClose_cancelsConnect(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", 0)
	started := blockingDial(c)
	done := goConnect(context.Background(), c)
	<-started
	if st := c.Status(); st.State != StateConnecting {
		t.Fatalf("state = %v, want connecting", st.State)
	}
	c.Close()
	if st := c.Status(); st != (Status{State: StateDisconnected}) {
		t.Errorf("Status() after Close = %+v, want disconnected without error", st)
	}
	if err := waitErr(t, done); !errors.Is(err, ErrClosed) {
		t.Errorf("Connect error = %v, want ErrClosed", err)
	}
}

func TestClose_discardsConnectionEstablishedAfterClose(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", 0)
	clientEnd, serverEnd := net.Pipe()
	t.Cleanup(func() { serverEnd.Close() })
	started, release := make(chan struct{}), make(chan struct{})
	c.dial = func(context.Context, string, string) (net.Conn, error) {
		close(started)
		<-release // ignores cancellation, like a dial that completes anyway
		return clientEnd, nil
	}
	done := goConnect(context.Background(), c)
	<-started
	c.Close()
	close(release)

	if err := waitErr(t, done); !errors.Is(err, ErrClosed) {
		t.Errorf("Connect error = %v, want ErrClosed", err)
	}
	if st := c.Status(); st.State != StateDisconnected {
		t.Errorf("state = %v, want disconnected", st.State)
	}
	if _, err := serverEnd.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("late connection: read error = %v, want io.EOF (closed by the client)", err)
	}
}

func TestClose(t *testing.T) {
	t.Run("before Connect does nothing", func(t *testing.T) {
		c := newClient(t, "127.0.0.1:502", 0)
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	t.Run("waits for the reader goroutine and is idempotent", func(t *testing.T) {
		c, p := connected(t, 0)
		l := c.link
		c.Close()
		select {
		case <-l.readerDone:
		default:
			t.Error("reader goroutine still running after Close")
		}
		c.Close()
		if st := c.Status(); st != (Status{State: StateDisconnected}) {
			t.Errorf("Status() = %+v, want disconnected", st)
		}
		p.expectClosed()
	})
	t.Run("after a loss clears the cause", func(t *testing.T) {
		c, p := connected(t, 0)
		p.close()
		waitState(t, c, StateLost)
		c.Close()
		if st := c.Status(); st != (Status{State: StateDisconnected}) {
			t.Errorf("Status() = %+v, want disconnected without error", st)
		}
	})
}

func TestConnect_reconnectsAfterCloseAndLoss(t *testing.T) {
	s := newServer(t)
	c := newClient(t, s.addr(), 0)
	roundTrip := func() {
		t.Helper()
		if err := c.Connect(context.Background()); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		if c.Status().Responding {
			t.Error("new connection reported as responding before any response")
		}
		p := s.accept(t)
		done := goDo(context.Background(), c, readRequest)
		p.reply(p.readADU(), readResponse)
		if res := wait(t, done); res.err != nil {
			t.Fatalf("Do: %v", res.err)
		}
		if !c.Status().Responding {
			t.Error("not responding after a valid response")
		}
		p.close()
	}
	roundTrip()
	waitState(t, c, StateLost)
	roundTrip()
	c.Close()
	roundTrip()
}

func TestConnectionLost_detectedWhileIdle(t *testing.T) {
	t.Run("server closes", func(t *testing.T) {
		c, p := connected(t, 0)
		p.close()
		st := waitState(t, c, StateLost)
		if !errors.Is(st.Err, io.EOF) || st.Responding {
			t.Errorf("Status() = %+v, want Err wrapping io.EOF, not responding", st)
		}
		_, err := c.Do(context.Background(), readRequest)
		wantTxError(t, err, false, ErrNotConnected)
	})
	t.Run("server sends a frame with protocol identifier 1", func(t *testing.T) {
		c, p := connected(t, 0)
		p.writeRaw([]byte{0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0xFF, 0x03})
		st := waitState(t, c, StateLost)
		if !errors.Is(st.Err, mbap.ErrProtocolID) {
			t.Errorf("Err = %v, want mbap.ErrProtocolID", st.Err)
		}
		p.expectClosed()
	})
}

func TestWatch_reportsEveryStateChange(t *testing.T) {
	s := newServer(t)
	c := newClient(t, s.addr(), 0)
	_, changed := c.Watch()
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	select {
	case <-changed:
	default:
		t.Error("Connect did not close the watch channel")
	}
	p := s.accept(t)

	_, changed = c.Watch()
	done := goDo(context.Background(), c, readRequest)
	p.reply(p.readADU(), readResponse)
	wait(t, done)
	if st := c.Status(); !st.Responding {
		t.Errorf("Responding = false after a valid response")
	}
	select {
	case <-changed:
	default:
		t.Error("first valid response did not close the watch channel")
	}

	_, changed = c.Watch()
	c.Close()
	select {
	case <-changed:
	default:
		t.Error("Close did not close the watch channel")
	}
}

func TestFrameReader_clearsDeadlineBetweenFrames(t *testing.T) {
	clientEnd, serverEnd := net.Pipe()
	t.Cleanup(func() { clientEnd.Close(); serverEnd.Close() })
	r := &frameReader{conn: clientEnd, timeout: shortTimeout}
	frame := []byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x02, 0xFF, 0x03}
	go func() {
		serverEnd.Write(frame)
	}()
	if _, err := mbap.ReadADU(r); err != nil {
		t.Fatalf("ReadADU: %v", err)
	}
	if err := r.begin(); err != nil {
		t.Fatalf("begin: %v", err)
	}
	// Idle longer than the frame timeout: the next frame is still read.
	idle := time.NewTimer(2 * shortTimeout)
	go func() {
		<-idle.C
		serverEnd.Write(frame)
	}()
	if _, err := mbap.ReadADU(r); err != nil {
		t.Errorf("ReadADU after an idle period: %v, want nil (deadline of the first frame not cleared)", err)
	}
}
