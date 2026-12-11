package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
)

// timed reports whether r records when the request was sent and its
// response read, in that order. A round trip of 0 is valid: where the
// monotonic clock is coarse (Windows), a fast exchange with an in-process
// server is sent and read within one clock reading.
func timed(r Result) bool {
	return !r.SentAt.IsZero() && !r.ReceivedAt.IsZero() && !r.ReceivedAt.Before(r.SentAt)
}

func TestDo_requestOnTheWire(t *testing.T) {
	for _, unitID := range []uint8{0x00, 0x01, 0xF7, 0xFF} {
		s := newServer(t)
		c, err := New(Config{Address: s.addr(), UnitID: unitID})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.Connect(context.Background()); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		p := s.accept(t)
		done := goDo(context.Background(), c, readRequest)

		// TCP §3.1.3: transaction identifier, protocol identifier 0, length
		// 1 + 5, the configured unit identifier, then the PDU.
		want := []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x06, unitID, 0x03, 0x00, 0x04, 0x00, 0x01}
		if got := p.readRaw(len(want)); !bytes.Equal(got, want) {
			t.Errorf("unit %d: request = % X, want % X", unitID, got, want)
		}
		p.writeRaw([]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x05, unitID, 0x03, 0x02, 0x12, 0x34})
		if res := wait(t, done); res.err != nil {
			t.Errorf("unit %d: Do: %v", unitID, res.err)
		}
	}
}

func TestDo_response(t *testing.T) {
	c, p := connected(t, 0)
	done := goDo(context.Background(), c, readRequest)
	req := p.readADU()
	p.reply(req, readResponse)
	res := wait(t, done)
	if res.err != nil {
		t.Fatalf("Do: %v", res.err)
	}
	r := res.r
	if r.Request.TransactionID != req.TransactionID || !bytes.Equal(r.Request.PDU, []byte{0x03, 0x00, 0x04, 0x00, 0x01}) {
		t.Errorf("Request = %+v, want the ADU the server read (%+v)", r.Request, req)
	}
	if !bytes.Equal(r.Response.PDU, readResponse) || r.Response.TransactionID != req.TransactionID {
		t.Errorf("Response = %+v, want the server's ADU", r.Response)
	}
	if r.PDU.Function != 0x03 || !bytes.Equal(r.PDU.Data, readResponse[1:]) {
		t.Errorf("PDU = %+v, want function 0x03 and data % X", r.PDU, readResponse[1:])
	}
	if !timed(r) || r.Deviations != nil {
		t.Errorf("SentAt %v, ReceivedAt %v, Deviations = %v; want both, in order, and none", r.SentAt, r.ReceivedAt, r.Deviations)
	}
	if !c.Status().Responding {
		t.Error("Responding = false after a valid response")
	}
}

func TestDo_requestDataIsCopied(t *testing.T) {
	c, p := connected(t, 0)
	req := modbus.PDU{Function: 0x03, Data: []byte{0x00, 0x04, 0x00, 0x01}}
	done := goDo(context.Background(), c, req)
	got := p.readADU()
	req.Data[1] = 0xEE // the caller reuses its buffer
	p.reply(got, readResponse)
	res := wait(t, done)
	if res.r.Request.PDU[2] != 0x04 {
		t.Errorf("Result.Request shares memory with the caller's request data")
	}
}

func TestDo_exceptionResponseIsAPositiveConfirmation(t *testing.T) {
	c, p := connected(t, 0)
	done := goDo(context.Background(), c, readRequest)
	p.reply(p.readADU(), []byte{0x83, 0x02}) // APP §7 example
	res := wait(t, done)
	if res.err != nil {
		t.Fatalf("Do: %v, want the exception response without error (TCP §4.4.1.3)", res.err)
	}
	if !res.r.PDU.Function.IsException() || !bytes.Equal(res.r.PDU.Data, []byte{0x02}) {
		t.Errorf("PDU = %+v, want exception 0x83 with code 02", res.r.PDU)
	}
	if !c.Status().Responding {
		t.Error("Responding = false after an exception response")
	}
}

func TestDo_transactionIDs(t *testing.T) {
	t.Run("start at 0 and increase by one per request", func(t *testing.T) {
		c, p := connected(t, 0)
		for want := range uint16(3) {
			done := goDo(context.Background(), c, readRequest)
			req := p.readADU()
			if req.TransactionID != want {
				t.Errorf("transaction identifier = %d, want %d", req.TransactionID, want)
			}
			p.reply(req, readResponse)
			wait(t, done)
		}
	})
	t.Run("wrap from 0xFFFF to 0 (TCP §4.4.1.2)", func(t *testing.T) {
		c, p := connected(t, 0)
		c.nextID = 0xFFFE
		for _, want := range []uint16{0xFFFE, 0xFFFF, 0x0000, 0x0001} {
			done := goDo(context.Background(), c, readRequest)
			req := p.readADU()
			if req.TransactionID != want {
				t.Errorf("transaction identifier = 0x%04X, want 0x%04X", req.TransactionID, want)
			}
			p.reply(req, readResponse)
			if res := wait(t, done); res.err != nil || res.r.Response.TransactionID != want {
				t.Errorf("transaction 0x%04X: response %+v, %v", want, res.r.Response, res.err)
			}
		}
	})
	t.Run("are consumed only by sent requests", func(t *testing.T) {
		c, p := connected(t, 0)
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		c.Do(cancelled, readRequest)
		c.Do(context.Background(), modbus.PDU{Function: 0x80})
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		if req.TransactionID != 0 {
			t.Errorf("first sent request has transaction identifier %d, want 0", req.TransactionID)
		}
		p.reply(req, readResponse)
		wait(t, done)
	})
}

func TestDo_responseMatching(t *testing.T) {
	t.Run("response with another transaction identifier is discarded (TCP §4.4.1.3)", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		p.send(mbap.ADU{TransactionID: req.TransactionID + 1, UnitID: req.UnitID, PDU: []byte{0x03, 0x02, 0xBA, 0xD0}})
		p.reply(req, readResponse)
		res := wait(t, done)
		if res.err != nil || !bytes.Equal(res.r.Response.PDU, readResponse) {
			t.Errorf("Do = %+v, %v, want the response with the matching identifier", res.r.Response, res.err)
		}
		if st := c.Status(); st.Discarded != 1 || st.State != StateConnected {
			t.Errorf("Status() = %+v, want 1 discarded response, still connected", st)
		}
	})
	t.Run("late response after a timeout does not answer the next request", func(t *testing.T) {
		c, p := connected(t, shortTimeout)
		first := goDo(context.Background(), c, readRequest)
		req1 := p.readADU()
		start := time.Now()
		res := wait(t, first)
		wantTxError(t, res.err, true, ErrTimeout)
		if elapsed := time.Since(start); elapsed > shortTimeout+time.Second {
			t.Errorf("timeout after %v, want about %v", elapsed, shortTimeout)
		}

		second := goDo(context.Background(), c, readRequest)
		req2 := p.readADU()
		p.reply(req1, []byte{0x03, 0x02, 0x00, 0x01}) // late
		p.reply(req2, []byte{0x03, 0x02, 0x00, 0x02})
		res = wait(t, second)
		if res.err != nil || !bytes.Equal(res.r.PDU.Data, []byte{0x02, 0x00, 0x02}) {
			t.Errorf("second Do = %+v, %v, want its own response", res.r.PDU, res.err)
		}
		if st := c.Status(); st.Discarded != 1 || st.State != StateConnected {
			t.Errorf("Status() = %+v, want 1 discarded response, still connected", st)
		}
	})
	t.Run("only mismatched responses mean a timeout", func(t *testing.T) {
		c, p := connected(t, shortTimeout)
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		p.send(mbap.ADU{TransactionID: req.TransactionID ^ 0x8000, UnitID: req.UnitID, PDU: readResponse})
		wantTxError(t, wait(t, done).err, true, ErrTimeout)
	})
	t.Run("response while no transaction is pending is discarded", func(t *testing.T) {
		c, p := connected(t, 0)
		// An identifier the next request does not get: one that matched
		// would be indistinguishable from its response.
		p.send(mbap.ADU{TransactionID: 0x7777, UnitID: 0xFF, PDU: readResponse})
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		p.reply(req, readResponse)
		if res := wait(t, done); res.err != nil {
			t.Fatalf("Do: %v", res.err)
		}
		// The reader handles frames in order, so the unsolicited one has
		// been counted before the response was delivered.
		if st := c.Status(); st.Discarded != 1 {
			t.Errorf("Discarded = %d, want 1", st.Discarded)
		}
	})
	t.Run("different unit identifier is a deviation, not an error", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		p.send(mbap.ADU{TransactionID: req.TransactionID, UnitID: 0x01, PDU: readResponse})
		res := wait(t, done)
		if res.err != nil {
			t.Fatalf("Do: %v", res.err)
		}
		want := []modbus.ProtocolDeviation{{Field: "MBAP unit identifier", Detail: "0x01, request 0xFF", Spec: "TCP §3.1.3, §4.4.1.3"}}
		if !slices.Equal(res.r.Deviations, want) {
			t.Errorf("Deviations = %v, want %v", res.r.Deviations, want)
		}
	})
}

func TestDo_invalidResponseKeepsTheConnection(t *testing.T) {
	tests := []struct {
		name string
		pdu  []byte
		kind error
	}{
		{"other function code", []byte{0x04, 0x02, 0x12, 0x34}, modbus.ErrFunctionCode},
		{"exception of another function code", []byte{0x84, 0x02}, modbus.ErrFunctionCode},
		{"exception response of 3 bytes", []byte{0x83, 0x02, 0x00}, modbus.ErrPDUSize},
		{"function code 0", []byte{0x00, 0x01}, modbus.ErrFunctionCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goDo(context.Background(), c, readRequest)
			p.reply(p.readADU(), tt.pdu)
			res := wait(t, done)
			wantTxError(t, res.err, true, tt.kind)
			var pe *modbus.ProtocolError
			if !errors.As(res.err, &pe) {
				t.Errorf("error = %v, want *modbus.ProtocolError", res.err)
			}
			if !bytes.Equal(res.r.Response.PDU, tt.pdu) {
				t.Errorf("Result.Response.PDU = % X, want the raw response % X", res.r.Response.PDU, tt.pdu)
			}
			if st := c.Status(); st.State != StateConnected || st.Responding {
				t.Errorf("Status() = %+v, want connected, not responding", st)
			}

			done = goDo(context.Background(), c, readRequest)
			p.reply(p.readADU(), readResponse)
			if res := wait(t, done); res.err != nil {
				t.Errorf("next Do: %v, want success on the same connection", res.err)
			}
		})
	}
}

func TestDo_framingErrorEndsTheConnection(t *testing.T) {
	tests := []struct {
		name  string
		frame func(tid uint16) []byte
		kind  error
	}{
		{"protocol identifier 1", func(tid uint16) []byte {
			return []byte{byte(tid >> 8), byte(tid), 0x00, 0x01, 0x00, 0x05, 0xFF, 0x03, 0x02, 0x12, 0x34}
		}, mbap.ErrProtocolID},
		{"length 0", func(tid uint16) []byte { return []byte{byte(tid >> 8), byte(tid), 0, 0, 0x00, 0x00, 0xFF} }, mbap.ErrLength},
		{"length 1", func(tid uint16) []byte { return []byte{byte(tid >> 8), byte(tid), 0, 0, 0x00, 0x01, 0xFF} }, mbap.ErrLength},
		{"length 255", func(tid uint16) []byte { return []byte{byte(tid >> 8), byte(tid), 0, 0, 0x00, 0xFF, 0xFF} }, mbap.ErrLength},
		{"length 0xFFFF", func(tid uint16) []byte { return []byte{byte(tid >> 8), byte(tid), 0, 0, 0xFF, 0xFF, 0xFF} }, mbap.ErrLength},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goDo(context.Background(), c, readRequest)
			p.writeRaw(tt.frame(p.readADU().TransactionID))
			res := wait(t, done)
			wantTxError(t, res.err, true, ErrConnectionLost, tt.kind)
			st := c.Status()
			if st.State != StateLost || !errors.Is(st.Err, tt.kind) {
				t.Errorf("Status() = %+v, want lost because of %v", st, tt.kind)
			}
			p.expectClosed()
		})
	}
}

func TestDo_connectionLoss(t *testing.T) {
	t.Run("server closes after reading the request", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goDo(context.Background(), c, readRequest)
		p.readADU()
		p.close()
		wantTxError(t, wait(t, done).err, true, ErrConnectionLost, io.EOF)
		if st := c.Status(); st.State != StateLost {
			t.Errorf("state = %v, want lost", st.State)
		}
	})
	t.Run("server closes in the middle of the response", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		p.writeRaw([]byte{byte(req.TransactionID >> 8), byte(req.TransactionID), 0, 0, 0, 5, 0xFF, 0x03})
		p.close()
		wantTxError(t, wait(t, done).err, true, ErrConnectionLost, io.ErrUnexpectedEOF)
	})
	t.Run("server stalls in the middle of the response", func(t *testing.T) {
		c, p := connected(t, shortTimeout)
		done := goDo(context.Background(), c, readRequest)
		req := p.readADU()
		p.writeRaw([]byte{byte(req.TransactionID >> 8), byte(req.TransactionID), 0, 0, 0, 5, 0xFF, 0x03})
		// The transaction timer and the frame deadline expire together;
		// either may end the transaction, but the connection must end.
		te := wantTxError(t, wait(t, done).err, true)
		if !errors.Is(te, ErrTimeout) && !errors.Is(te, ErrConnectionLost) {
			t.Errorf("error = %v, want ErrTimeout or ErrConnectionLost", te)
		}
		st := waitState(t, c, StateLost)
		if !errors.Is(st.Err, os.ErrDeadlineExceeded) {
			t.Errorf("Err = %v, want a frame deadline", st.Err)
		}
		p.expectClosed()
	})
	t.Run("queued request is not sent when the connection ends", func(t *testing.T) {
		c, p := connected(t, 0)
		queued := queueSignals(c)
		first := goDo(context.Background(), c, readRequest)
		p.readADU()
		second := goDo(context.Background(), c, readRequest)
		waitQueued(t, queued, 2)
		p.close()
		wantTxError(t, wait(t, first).err, true, ErrConnectionLost)
		wantTxError(t, wait(t, second).err, false, ErrNotConnected)
	})
}

// TestDo_ADR0003_requestIsNeverRepeated: after a connection loss the
// request is reported as sent with an unknown effect; it is not sent again,
// neither on the old connection nor after a reconnect.
func TestDo_ADR0003_requestIsNeverRepeated(t *testing.T) {
	s := newServer(t)
	c := newClient(t, s.addr(), 0)
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	old := s.accept(t)
	done := goDo(context.Background(), c, writeRequest)
	write := old.readADU()
	if write.PDU[0] != 0x06 {
		t.Fatalf("server read function code 0x%02X, want 0x06", write.PDU[0])
	}
	old.close()
	wantTxError(t, wait(t, done).err, true, ErrConnectionLost)
	waitState(t, c, StateLost)

	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	p := s.accept(t)
	done = goDo(context.Background(), c, readRequest)
	// The first frame on the new connection is the new read, with the
	// next identifier: the write was not replayed.
	req := p.readADU()
	if req.PDU[0] != 0x03 || req.TransactionID != write.TransactionID+1 {
		t.Errorf("first request after reconnect: function 0x%02X, identifier %d; want the read 0x03 with identifier %d",
			req.PDU[0], req.TransactionID, write.TransactionID+1)
	}
	p.reply(req, readResponse)
	wait(t, done)
	c.Close()
	p.expectClosed()
}

func TestDo_ADR0003_timedOutWriteIsNotRepeated(t *testing.T) {
	c, p := connected(t, shortTimeout)
	done := goDo(context.Background(), c, writeRequest)
	write := p.readADU()
	wantTxError(t, wait(t, done).err, true, ErrTimeout)

	done = goDo(context.Background(), c, readRequest)
	req := p.readADU()
	if req.PDU[0] != 0x03 || req.TransactionID != write.TransactionID+1 {
		t.Errorf("next frame: function 0x%02X, identifier %d; want the read with identifier %d", req.PDU[0], req.TransactionID, write.TransactionID+1)
	}
	p.reply(write, writeResponse) // late, discarded
	p.reply(req, readResponse)
	if res := wait(t, done); res.err != nil {
		t.Errorf("Do: %v", res.err)
	}
}

func TestDo_timeoutWhenServerNeverAnswers(t *testing.T) {
	c, p := connected(t, shortTimeout)
	start := time.Now()
	done := goDo(context.Background(), c, readRequest)
	p.readADU()
	res := wait(t, done)
	elapsed := time.Since(start)
	wantTxError(t, res.err, true, ErrTimeout)
	if elapsed < shortTimeout || elapsed > shortTimeout+time.Second {
		t.Errorf("Do returned after %v, want about %v", elapsed, shortTimeout)
	}
	if !bytes.Equal(res.r.Request.PDU, []byte{0x03, 0x00, 0x04, 0x00, 0x01}) || res.r.SentAt.IsZero() || res.r.RoundTrip() != 0 {
		t.Errorf("Result = %+v, want the sent request without response", res.r)
	}
	if st := c.Status(); st.State != StateConnected {
		t.Errorf("state = %v, want connected: a timeout does not break the framing", st.State)
	}

	// A reader blocked on a silent server ends promptly with Close.
	closed := make(chan struct{})
	go func() {
		c.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(testTimeout):
		t.Fatal("Close blocked")
	}
	p.expectClosed()
}

func TestDo_notConnected(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", 0)
	_, err := c.Do(context.Background(), readRequest)
	wantTxError(t, err, false, ErrNotConnected)
}

func TestDo_invalidRequestIsNotSent(t *testing.T) {
	tests := []struct {
		name string
		req  modbus.PDU
		kind error
	}{
		{"function code 0", modbus.PDU{Function: 0x00}, modbus.ErrFunctionCode},
		{"function code 0x80", modbus.PDU{Function: 0x80}, modbus.ErrFunctionCode},
		{"PDU of 254 bytes", modbus.PDU{Function: 0x10, Data: make([]byte, 253)}, modbus.ErrPDUSize},
	}
	c, p := connected(t, 0)
	for _, tt := range tests {
		_, err := c.Do(context.Background(), tt.req)
		wantTxError(t, err, false, tt.kind)
	}
	c.Close()
	p.expectClosed()
}

func TestDo_cancellation(t *testing.T) {
	t.Run("context ended before the call", func(t *testing.T) {
		c, p := connected(t, 0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := c.Do(ctx, readRequest)
		wantTxError(t, err, false, context.Canceled)
		c.Close()
		p.expectClosed()
	})
	t.Run("queued request is abandoned unsent", func(t *testing.T) {
		c, p := connected(t, 0)
		queued := queueSignals(c)
		first := goDo(context.Background(), c, readRequest)
		req1 := p.readADU()
		ctx, cancel := context.WithCancel(context.Background())
		second := goDo(ctx, c, writeRequest)
		waitQueued(t, queued, 2)
		cancel()
		wantTxError(t, wait(t, second).err, false, context.Canceled)

		p.reply(req1, readResponse)
		if res := wait(t, first); res.err != nil {
			t.Fatalf("first Do: %v", res.err)
		}
		third := goDo(context.Background(), c, readRequest)
		req3 := p.readADU()
		if req3.PDU[0] != 0x03 || req3.TransactionID != req1.TransactionID+1 {
			t.Errorf("next frame: function 0x%02X, identifier %d; want the third request, identifier %d (the cancelled write never sent)",
				req3.PDU[0], req3.TransactionID, req1.TransactionID+1)
		}
		p.reply(req3, readResponse)
		wait(t, third)
	})
	t.Run("after sending returns at once and keeps the transaction outstanding", func(t *testing.T) {
		c, p := connected(t, 0)
		ctx, cancel := context.WithCancel(context.Background())
		first := goDo(ctx, c, writeRequest)
		req1 := p.readADU()
		cancel()
		res := wait(t, first)
		te := wantTxError(t, res.err, true, context.Canceled)
		if te.TransactionID != req1.TransactionID || res.r.SentAt.IsZero() {
			t.Errorf("error identifier %d, SentAt %v; want %d and a send time", te.TransactionID, res.r.SentAt, req1.TransactionID)
		}

		// ADR 0002: the abandoned transaction still occupies the
		// connection until its response arrives.
		short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancelShort()
		_, err := c.Do(short, readRequest)
		wantTxError(t, err, false, context.DeadlineExceeded)

		p.reply(req1, writeResponse)
		second := goDo(context.Background(), c, readRequest)
		req2 := p.readADU()
		if req2.TransactionID != req1.TransactionID+1 {
			t.Errorf("identifier %d, want %d", req2.TransactionID, req1.TransactionID+1)
		}
		p.reply(req2, readResponse)
		if res := wait(t, second); res.err != nil || !bytes.Equal(res.r.Response.PDU, readResponse) {
			t.Errorf("second Do = %+v, %v, want its own response", res.r.Response, res.err)
		}
		if st := c.Status(); st.Discarded != 0 {
			t.Errorf("Discarded = %d, want 0: the response completed the abandoned transaction", st.Discarded)
		}
	})
	t.Run("Close fails the outstanding transaction as sent", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goDo(context.Background(), c, writeRequest)
		p.readADU()
		c.Close()
		wantTxError(t, wait(t, done).err, true, ErrClosed)
		if st := c.Status(); st != (Status{State: StateDisconnected}) {
			t.Errorf("Status() = %+v, want disconnected", st)
		}
	})
}

// TestDo_ADR0002_secondRequestWaitsForTheFirst: a request is sent only when
// no other transaction is outstanding on the connection.
func TestDo_ADR0002_secondRequestWaitsForTheFirst(t *testing.T) {
	c, p := connected(t, 0)
	queued := queueSignals(c)
	first := goDo(context.Background(), c, readRequest)
	req1 := p.readADU()
	second := goDo(context.Background(), c, writeRequest)
	waitQueued(t, queued, 2)
	p.expectSilence(50 * time.Millisecond)
	select {
	case res := <-second:
		t.Fatalf("second Do returned %v while the first was outstanding", res.err)
	default:
	}
	p.reply(req1, readResponse)
	wait(t, first)
	req2 := p.readADU()
	if req2.PDU[0] != 0x06 {
		t.Errorf("second request function 0x%02X, want 0x06", req2.PDU[0])
	}
	p.reply(req2, writeResponse)
	if res := wait(t, second); res.err != nil {
		t.Errorf("second Do: %v", res.err)
	}
}

func TestDo_writeFailureEndsTheConnection(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", shortTimeout)
	clientEnd, serverEnd := net.Pipe()
	t.Cleanup(func() { serverEnd.Close() })
	c.dial = func(context.Context, string, string) (net.Conn, error) { return clientEnd, nil }
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	// net.Pipe has no buffer: a write blocks until the server reads,
	// which it never does, so the write deadline expires.
	te := wantTxError(t, wait(t, goDo(context.Background(), c, writeRequest)).err, true)
	if !errors.Is(te, ErrTimeout) && !errors.Is(te, ErrConnectionLost) {
		t.Errorf("error = %v, want ErrTimeout or ErrConnectionLost", te)
	}
	st := waitState(t, c, StateLost)
	if !errors.Is(st.Err, os.ErrDeadlineExceeded) {
		t.Errorf("Err = %v, want the write deadline", st.Err)
	}
}

func TestDo_concurrentCallers(t *testing.T) {
	const callers, requests = 16, 25
	c, p := connected(t, 0)
	served := make(chan struct{})
	go func() {
		p.serveEcho(0)
		close(served)
	}()

	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			for j := range requests {
				addr := uint16(i*requests + j)
				req := modbus.PDU{Function: 0x03, Data: []byte{byte(addr >> 8), byte(addr), 0x00, 0x01}}
				r, err := c.Do(context.Background(), req)
				if err != nil {
					t.Errorf("caller %d: Do: %v", i, err)
					return
				}
				if want := []byte{0x02, byte(addr >> 8), byte(addr)}; !bytes.Equal(r.PDU.Data, want) {
					t.Errorf("caller %d got response % X, want % X: responses mixed up", i, r.PDU.Data, want)
				}
			}
		})
	}
	wg.Wait()
	c.Close()
	<-served
	if st := c.Status(); st.Discarded != 0 {
		t.Errorf("Discarded = %d, want 0", st.Discarded)
	}
	if c.nextID != callers*requests {
		t.Errorf("%d transaction identifiers used, want %d", c.nextID, callers*requests)
	}
}

// TestClient_concurrentLifecycle runs Do, Status, Close and Connect from
// many goroutines at once. It asserts that every call returns, that Do
// reports errors only as *TransactionError, and that the client ends in a
// consistent state; together with the race detector it covers the
// interleavings the targeted tests cannot.
func TestClient_concurrentLifecycle(t *testing.T) {
	s := newServer(t)
	var echo sync.WaitGroup
	stop, forwarded := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(forwarded)
		for {
			select {
			case p := <-s.peers:
				echo.Go(func() { p.serveEcho(-1) })
			case <-stop:
				return
			}
		}
	}()
	c := newClient(t, s.addr(), shortTimeout)

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 50 {
				switch (i + j) % 4 {
				case 0:
					if err := c.Connect(context.Background()); err != nil &&
						!errors.Is(err, ErrAlreadyConnected) && !errors.Is(err, ErrClosed) {
						t.Errorf("Connect: %v", err)
					}
				case 1, 2:
					ctx, cancel := context.WithTimeout(context.Background(), time.Duration(j%5)*time.Millisecond)
					_, err := c.Do(ctx, readRequest)
					cancel()
					var te *TransactionError
					if err != nil && !errors.As(err, &te) {
						t.Errorf("Do error %v (%T), want *TransactionError", err, err)
					}
				case 3:
					if j%10 == 3 {
						c.Close()
					}
					c.Status()
				}
			}
		})
	}
	finished := make(chan struct{})
	go func() {
		wg.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(4 * testTimeout):
		t.Fatal("concurrent calls did not finish: deadlock")
	}
	c.Close()
	// Every connection the client opened is closed now, so every echo
	// server ends.
	close(stop)
	<-forwarded
	echo.Wait()
	if st := c.Status(); st.State != StateDisconnected {
		t.Errorf("state after Close = %v, want disconnected", st.State)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != nil || len(c.slot) != 0 || c.link != nil {
		t.Errorf("after Close: pending %v, slot %d, link %v; want all released", c.pending, len(c.slot), c.link)
	}
}

// deadlineFailingConn is a connection whose SetWriteDeadline fails, as it
// does on a socket that has been closed.
type deadlineFailingConn struct{ net.Conn }

func (deadlineFailingConn) SetWriteDeadline(time.Time) error { return net.ErrClosed }

func TestDo_failingWriteDeadlineMeansNotSent(t *testing.T) {
	c := newClient(t, "127.0.0.1:502", 0)
	clientEnd, serverEnd := net.Pipe()
	t.Cleanup(func() { serverEnd.Close() })
	c.dial = func(context.Context, string, string) (net.Conn, error) {
		return deadlineFailingConn{clientEnd}, nil
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.Do(context.Background(), writeRequest)
	wantTxError(t, err, false, ErrNotConnected, net.ErrClosed)
	if len(c.slot) != 0 {
		t.Error("slot still held after an unsent request")
	}
	if st := c.Status(); st.State != StateLost || !errors.Is(st.Err, net.ErrClosed) {
		t.Errorf("Status() = %+v, want lost: a socket without write deadline is not used", st)
	}
}

func TestTransactionError_Error(t *testing.T) {
	tests := []struct {
		err  *TransactionError
		want string
	}{
		{&TransactionError{Err: ErrNotConnected}, "modbus transaction (not sent): client: not connected"},
		{&TransactionError{Sent: true, TransactionID: 0x1501, Err: ErrTimeout}, "modbus transaction 0x1501 (sent): client: response timeout"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q, want %q", got, tt.want)
		}
	}
}
