package client

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// fillQueue writes a FIFO queue into the deterministic server's holding
// registers: the count at pointer, the values after it, as in the APP
// §6.18 example.
func fillQueue(t *testing.T, c *Client, pointer uint16, values ...uint16) {
	t.Helper()
	if _, err := c.WriteMultipleRegisters(context.Background(), pointer, append([]uint16{uint16(len(values))}, values...)); err != nil {
		t.Fatalf("writing the queue at %d: %v", pointer, err)
	}
}

func TestReadFIFOQueue_againstDeterministicServer(t *testing.T) {
	queue := func(n int) []uint16 {
		v := make([]uint16, n)
		for i := range v {
			v[i] = uint16(0xF000 + 3*i)
		}
		return v
	}
	tests := []struct {
		name    string
		pointer uint16
		values  []uint16
	}{
		{"the APP §6.18 example: two registers at pointer 1246", 1246, []uint16{440, 4740}},
		{"an empty queue", 0, []uint16{}},
		{"one register", 7, queue(1)},
		{"31 registers, the most", 100, queue(31)},
		{"31 registers ending at the last address", 0xFFFF - 31, queue(31)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
			c := connectTo(t, s.Addr())
			fillQueue(t, c, tt.pointer, tt.values...)

			r, err := c.ReadFIFOQueue(context.Background(), tt.pointer)

			if err != nil || r.Values == nil || !slices.Equal(r.Values, tt.values) {
				t.Fatalf("ReadFIFOQueue = %v (nil: %v), %v; want %v", r.Values, r.Values == nil, err, tt.values)
			}
			if want := []byte{0x18, byte(tt.pointer >> 8), byte(tt.pointer)}; !bytes.Equal(r.Request.PDU, want) || r.Deviations != nil {
				t.Errorf("request % X, deviations %v; want % X and none", r.Request.PDU, r.Deviations, want)
			}
			// APP §6.18: the read does not clear the queue.
			again, err := c.ReadFIFOQueue(context.Background(), tt.pointer)
			if err != nil || !slices.Equal(again.Values, tt.values) {
				t.Errorf("second read = %v, %v; want the same queue", again.Values, err)
			}
		})
	}
}

func TestReadFIFOQueue_exceptionResponsesFromDeterministicServer(t *testing.T) {
	tests := []struct {
		name    string
		cfg     modbustest.Config
		count   uint16 // written to the pointer register at address 10
		pointer uint16
		want    modbus.ExceptionCode
	}{
		{"FIFO count 32 is refused with exception 03", modbustest.Config{Size: 100}, 32, 10, modbus.IllegalDataValue},
		{"pointer beyond the table", modbustest.Config{Size: 100}, 0, 100, modbus.IllegalDataAddress},
		{"queue beyond the table", modbustest.Config{Size: 100}, 0, 99, modbus.IllegalDataAddress},
		{"function code not supported", modbustest.Config{Size: 100, Unsupported: []byte{0x18}}, 0, 10, modbus.IllegalFunction},
		{"server failed to read", modbustest.Config{Size: 100, Failing: []byte{0x18}}, 0, 10, modbus.ServerDeviceFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, tt.cfg)
			c := connectTo(t, s.Addr())
			if _, err := c.WriteSingleRegister(context.Background(), 10, tt.count); err != nil {
				t.Fatalf("writing the FIFO count: %v", err)
			}
			if _, err := c.WriteSingleRegister(context.Background(), 99, 1); err != nil {
				t.Fatalf("writing the FIFO count: %v", err)
			}

			r, err := c.ReadFIFOQueue(context.Background(), tt.pointer)

			wantTxError(t, err, true)
			var ee *modbus.ExceptionError
			if !errors.As(err, &ee) || *ee != (modbus.ExceptionError{Function: modbus.ReadFIFOQueue, Code: tt.want}) || r.Values != nil {
				t.Fatalf("error = %v, values %v; want exception %#02x and no values", err, r.Values, tt.want)
			}
		})
	}
}

func TestReadFIFOQueue_malformedResponsesYieldNoValues(t *testing.T) {
	thirtyTwo := append([]byte{0x18, 0x00, 0x42, 0x00, 0x20}, make([]byte, 64)...)
	tests := []struct {
		name    string
		resp    []byte
		wantErr error
	}{
		{"FIFO count 32", thirtyTwo, modbus.ErrFieldValue},
		{"byte count does not match the FIFO count", []byte{0x18, 0x00, 0x04, 0x00, 0x02, 0x01, 0xB8}, modbus.ErrByteCount},
		{"byte count 0", []byte{0x18, 0x00, 0x00}, modbus.ErrByteCount},
		{"values truncated", []byte{0x18, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12}, modbus.ErrTruncated},
		{"trailing byte", []byte{0x18, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12, 0x84, 0x00}, modbus.ErrTrailingData},
		{"one-byte byte count", []byte{0x18, 0x04, 0x01, 0xB8, 0x12, 0x84}, modbus.ErrTruncated},
		{"answered by Read Holding Registers", []byte{0x03, 0x02, 0x00, 0x01}, modbus.ErrFunctionCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := make(chan struct{})
			var r FIFOResult
			var err error
			go func() {
				defer close(done)
				r, err = c.ReadFIFOQueue(context.Background(), 0x04DE)
			}()
			p.reply(p.readADU(), tt.resp)
			select {
			case <-done:
			case <-time.After(testTimeout):
				t.Fatal("ReadFIFOQueue did not return")
			}

			wantTxError(t, err, true, tt.wantErr)
			var pe *modbus.ProtocolError
			if !errors.As(err, &pe) || r.Values != nil {
				t.Errorf("error %v, values %v; want a *modbus.ProtocolError and no values", err, r.Values)
			}
			if !bytes.Equal(r.Response.PDU, tt.resp) {
				t.Errorf("Result.Response.PDU = % X, want the raw response % X", r.Response.PDU, tt.resp)
			}
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Errorf("state = %v, want connected", st.State)
			}
		})
	}
}

func TestReadFIFOQueue_notSentWhenNotConnectedOrCancelled(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := newClient(t, s.Addr(), 0)
	_, err := c.ReadFIFOQueue(context.Background(), 0)
	wantTxError(t, err, false, ErrNotConnected)

	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.ReadFIFOQueue(ctx, 0)
	wantTxError(t, err, false, context.Canceled)
	_, err = c.ReadFileRecord(ctx, []modbus.FileRecordRange{{File: 1, Record: 0, Length: 1}})
	wantTxError(t, err, false, context.Canceled)

	if got := s.Requests(); got != 0 {
		t.Errorf("server received %d requests, want none", got)
	}
}
