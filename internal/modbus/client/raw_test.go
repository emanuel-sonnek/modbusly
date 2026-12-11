package client

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// rawWrite is a raw request of the user-defined function code 0x41
// carrying address and quantity, so that the write tests that do not read
// back the data tables (allWriteMethods) also run for raw requests. Any
// normal response confirms it.
var rawWrite = writeMethod{
	name: "RawRequest", fc: 0x41, max: 1,
	write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
		return c.RawRequest(ctx, modbus.PDU{Function: 0x41, Data: be(a, uint16(n))}, modbus.CategoryUserDefined)
	},
	ack: func(a uint16, n int) []byte { return []byte{0x41, 0x00} },
}

func TestRawRequest_reachesTheServerUnchanged(t *testing.T) {
	tests := []struct {
		name     string
		req      modbus.PDU
		category modbus.FunctionCategory
		resp     []byte
	}{
		{"user-defined 0x41 without data", modbus.PDU{Function: 0x41}, modbus.CategoryUserDefined, []byte{0x41, 0x01, 0x02}},
		{"user-defined 0x6E with 252 data bytes", modbus.PDU{Function: 0x6E, Data: bytes.Repeat([]byte{0xA5}, 252)}, modbus.CategoryUserDefined, []byte{0x6E}},
		{"serial-line-only Report Server ID", modbus.PDU{Function: 0x11}, modbus.CategorySerialLineOnly, []byte{0x11, 0x02, 0xB4, 0xFF}},
		{"serial-line-only Diagnostics Return Query Data", modbus.PDU{Function: 0x08, Data: []byte{0x00, 0x00, 0xA5, 0x37}}, modbus.CategorySerialLineOnly, []byte{0x08, 0x00, 0x00, 0xA5, 0x37}},
		{"reserved 0x5A", modbus.PDU{Function: 0x5A, Data: []byte{0x01}}, modbus.CategoryReserved, []byte{0x5A, 0x00}},
		{"reserved MEI type 0x0F", modbus.PDU{Function: 0x2B, Data: []byte{0x0F, 0x01}}, modbus.CategoryReserved, []byte{0x2B, 0x0F}},
		{"unassigned 0x7C", modbus.PDU{Function: 0x7C, Data: []byte{0xFF}}, modbus.CategoryUnassigned, []byte{0x7C, 0xFF}},
		{"CANopen General Reference", modbus.PDU{Function: 0x2B, Data: []byte{0x0D, 0x00, 0x10, 0x18}}, modbus.CategoryPublic, []byte{0x2B, 0x0D, 0x12}},
		{"public Read Holding Registers", modbus.PDU{Function: 0x03, Data: []byte{0x00, 0x04, 0x00, 0x01}}, modbus.CategoryPublic, readResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			data := bytes.Clone(tt.req.Data)
			done := make(chan writeDone, 1)
			go func() {
				r, err := c.RawRequest(context.Background(), tt.req, tt.category)
				done <- writeDone{r, err}
			}()
			got := p.readADU()
			if want := append([]byte{byte(tt.req.Function)}, data...); !bytes.Equal(got.PDU, want) {
				t.Errorf("server received % X, want % X", got.PDU, want)
			}
			p.reply(got, tt.resp)

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeConfirmed)
			if d.r.PDU.Function != tt.req.Function || !bytes.Equal(d.r.PDU.Data, tt.resp[1:]) || !bytes.Equal(d.r.Response.PDU, tt.resp) {
				t.Errorf("response %+v, want the raw response % X", d.r.PDU, tt.resp)
			}
			p.expectSilence(50 * time.Millisecond)
		})
	}
}

func TestRawRequest_notSentUnlessValidAndConfirmed(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: 100})
	c := connectTo(t, s.Addr())
	tests := []struct {
		name     string
		req      modbus.PDU
		category modbus.FunctionCategory
		wantErr  error
	}{
		{"reserved code confirmed as user-defined", modbus.PDU{Function: 0x5A}, modbus.CategoryUserDefined, modbus.ErrCategory},
		{"serial-line-only code confirmed as public", modbus.PDU{Function: 0x11}, modbus.CategoryPublic, modbus.ErrCategory},
		{"reserved Diagnostics sub-function confirmed as serial line only", modbus.PDU{Function: 0x08, Data: []byte{0x00, 0x13}}, modbus.CategorySerialLineOnly, modbus.ErrCategory},
		{"reserved MEI type confirmed as public", modbus.PDU{Function: 0x2B, Data: []byte{0x0C}}, modbus.CategoryPublic, modbus.ErrCategory},
		{"no category confirmed", modbus.PDU{Function: 0x41}, modbus.CategoryInvalid, modbus.ErrCategory},
		{"function code 0", modbus.PDU{Function: 0x00}, modbus.CategoryInvalid, modbus.ErrFunctionCode},
		{"exception function code 0xC1", modbus.PDU{Function: 0xC1}, modbus.CategoryInvalid, modbus.ErrFunctionCode},
		{"254-byte PDU", modbus.PDU{Function: 0x41, Data: make([]byte, 253)}, modbus.CategoryUserDefined, modbus.ErrPDUSize},
		{"Diagnostics without sub-function", modbus.PDU{Function: 0x08}, modbus.CategorySerialLineOnly, modbus.ErrPDUSize},
		{"0x2B without MEI type", modbus.PDU{Function: 0x2B}, modbus.CategoryPublic, modbus.ErrPDUSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := c.RawRequest(context.Background(), tt.req, tt.category)

			wantTxError(t, err, false, tt.wantErr)
			wantOutcome(t, writeDone{r, err}, OutcomeNotSent)
		})
	}
	if n := s.Requests(); n != 0 {
		t.Errorf("server received %d requests, want none", n)
	}
}

func TestRawRequest_againstDeterministicServer(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity(0x83, 0)})
	c := connectTo(t, s.Addr())

	t.Run("public read answers as the typed method", func(t *testing.T) {
		raw, err := c.RawRequest(context.Background(), modbus.PDU{Function: 0x03, Data: []byte{0x00, 0x05, 0x00, 0x03}}, modbus.CategoryPublic)
		if err != nil {
			t.Fatalf("RawRequest: %v", err)
		}
		typed, err := c.ReadHoldingRegisters(context.Background(), 5, 3)
		if err != nil || !bytes.Equal(raw.Response.PDU, typed.Response.PDU) {
			t.Errorf("raw response % X, typed % X (%v)", raw.Response.PDU, typed.Response.PDU, err)
		}
	})
	t.Run("Read Device Identification answers as the typed method", func(t *testing.T) {
		raw, err := c.RawRequest(context.Background(), modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x04, 0x06}}, modbus.CategoryPublic)
		if err != nil {
			t.Fatalf("RawRequest: %v", err)
		}
		typed, err := c.ReadDeviceIdentificationObject(context.Background(), 0x06)
		if err != nil || !bytes.Equal(raw.Response.PDU, typed.Response.PDU) {
			t.Errorf("raw response % X, typed % X (%v)", raw.Response.PDU, typed.Response.PDU, err)
		}
	})
	t.Run("user-defined code the server implements", func(t *testing.T) {
		r, err := c.RawRequest(context.Background(), modbus.PDU{Function: 0x64, Data: []byte{1, 2, 3}}, modbus.CategoryUserDefined)
		wantOutcome(t, writeDone{r, err}, OutcomeConfirmed)
		if want := []byte{0x64, 3, 2, 1}; !bytes.Equal(r.Response.PDU, want) {
			t.Errorf("response % X, want % X", r.Response.PDU, want)
		}
	})
	exceptions := []struct {
		name     string
		req      modbus.PDU
		category modbus.FunctionCategory
		code     modbus.ExceptionCode
		outcome  WriteOutcome
	}{
		{"user-defined code the server lacks", modbus.PDU{Function: 0x41}, modbus.CategoryUserDefined, modbus.IllegalFunction, OutcomeRejected},
		{"CANopen General Reference the server lacks", modbus.PDU{Function: 0x2B, Data: []byte{0x0D, 0x00}}, modbus.CategoryPublic, modbus.IllegalFunction, OutcomeRejected},
		{"Read Device ID code 05", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x05, 0x00}}, modbus.CategoryPublic, modbus.IllegalDataValue, OutcomeRejected},
		{"Read Device Identification without object ID", modbus.PDU{Function: 0x2B, Data: []byte{0x0E, 0x01}}, modbus.CategoryPublic, modbus.IllegalDataValue, OutcomeRejected},
		{"serial-line-only Read Exception Status", modbus.PDU{Function: 0x07}, modbus.CategorySerialLineOnly, modbus.IllegalFunction, OutcomeRejected},
	}
	for _, tt := range exceptions {
		t.Run(tt.name, func(t *testing.T) {
			r, err := c.RawRequest(context.Background(), tt.req, tt.category)

			wantOutcome(t, writeDone{r, err}, tt.outcome)
			var ee *modbus.ExceptionError
			if !errors.As(err, &ee) || *ee != (modbus.ExceptionError{Function: tt.req.Function, Code: tt.code}) {
				t.Errorf("error %v, want exception %#02x", err, tt.code)
			}
			if want := []byte{byte(tt.req.Function) | 0x80, byte(tt.code)}; !bytes.Equal(r.Response.PDU, want) {
				t.Errorf("response % X, want % X", r.Response.PDU, want)
			}
		})
	}
}

func TestRawRequest_malformedResponsesAreUnknown(t *testing.T) {
	tests := []struct {
		name string
		req  modbus.PDU
		resp []byte
		kind error
	}{
		{"another function code", modbus.PDU{Function: 0x41}, []byte{0x42, 0x00}, modbus.ErrFunctionCode},
		{"exception response of 3 bytes", modbus.PDU{Function: 0x41}, []byte{0xC1, 0x01, 0x00}, modbus.ErrPDUSize},
		{"0x2B answered with another MEI type", modbus.PDU{Function: 0x2B, Data: []byte{0x0D, 0x01}}, []byte{0x2B, 0x0E, 0x01}, modbus.ErrEcho},
		{"0x2B answered without MEI type", modbus.PDU{Function: 0x2B, Data: []byte{0x0D, 0x01}}, []byte{0x2B}, modbus.ErrTruncated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := make(chan writeDone, 1)
			go func() {
				r, err := c.RawRequest(context.Background(), tt.req, modbus.ClassifyRequest(tt.req))
				done <- writeDone{r, err}
			}()
			p.reply(p.readADU(), tt.resp)

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, tt.kind)
			if !bytes.Equal(d.r.Response.PDU, tt.resp) {
				t.Errorf("response % X, want the raw response % X", d.r.Response.PDU, tt.resp)
			}
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Errorf("state %v, want connected", st.State)
			}
		})
	}
}

func TestRawRequest_everyCategoryOfEveryFunctionCode(t *testing.T) {
	// Each request function code is sent exactly when it is confirmed
	// with its own category.
	c, p := connected(t, 0)
	for fc := 1; fc < 0x80; fc++ {
		req := modbus.PDU{Function: modbus.FunctionCode(fc), Data: []byte{0x0E, 0x00, 0x00}}
		own := modbus.ClassifyRequest(req)
		for cat := modbus.CategoryInvalid; cat <= modbus.CategoryUnassigned; cat++ {
			if cat == own {
				continue
			}
			if _, err := c.RawRequest(context.Background(), req, cat); !errors.Is(err, modbus.ErrCategory) {
				t.Fatalf("0x%02X confirmed as %v: error %v, want ErrCategory", fc, cat, err)
			}
		}
		done := make(chan writeDone, 1)
		go func() {
			r, err := c.RawRequest(context.Background(), req, own)
			done <- writeDone{r, err}
		}()
		got := p.readADU()
		if got.PDU[0] != byte(fc) {
			t.Fatalf("server received function code 0x%02X, want 0x%02X", got.PDU[0], fc)
		}
		p.reply(got, []byte{byte(fc) | 0x80, 0x01})
		if d := waitWrite(t, done); d.r.Outcome != OutcomeRejected {
			t.Errorf("0x%02X (%v): outcome %v, want rejected", fc, own, d.r.Outcome)
		}
	}
	p.expectSilence(50 * time.Millisecond)
}
