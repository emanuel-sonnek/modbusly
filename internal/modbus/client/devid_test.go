package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// testIdentity is a device with objects of every category: the basic
// objects of the APP §6.21 example, two regular objects, a reserved one and
// two private ones.
func testIdentity(conformity byte, segment int) *modbustest.Identity {
	return &modbustest.Identity{
		Conformity: conformity,
		Segment:    segment,
		Objects: map[byte]string{
			0x00: "Company identification",
			0x01: "Product code XX",
			0x02: "V2.11",
			0x04: "Product name",
			0x06: "User application",
			0x20: "reserved object",
			0x80: "private 0x80",
			0xFE: strings.Repeat("P", 200),
		},
	}
}

// identityObjects returns the objects of id that a stream of category code
// carries, in ascending order: APP §6.21 categories, capped at the
// server's conformity level.
func identityObjects(id *modbustest.Identity, code modbus.ReadDeviceIDCode) []modbus.DeviceObject {
	level := min(byte(code), id.Conformity&0x7F)
	var objs []modbus.DeviceObject
	for oid := range 256 {
		v, ok := id.Objects[byte(oid)]
		cat := byte(2)
		if oid <= 2 {
			cat = 1
		} else if oid >= 0x80 {
			cat = 3
		}
		if ok && cat <= level {
			objs = append(objs, modbus.DeviceObject{ID: byte(oid), Value: []byte(v)})
		}
	}
	return objs
}

func equalObjects(a, b []modbus.DeviceObject) bool {
	return slices.EqualFunc(a, b, func(x, y modbus.DeviceObject) bool { return x.ID == y.ID && bytes.Equal(x.Value, y.Value) })
}

func TestReadDeviceIdentification_againstDeterministicServer(t *testing.T) {
	tests := []struct {
		name       string
		identity   *modbustest.Identity
		code       modbus.ReadDeviceIDCode
		wantObject []uint8 // object ID of each request
	}{
		{"basic stream in one transaction", testIdentity(0x83, 0), modbus.ReadDeviceIDBasic, []uint8{0x00}},
		{"regular stream in one transaction", testIdentity(0x83, 0), modbus.ReadDeviceIDRegular, []uint8{0x00}},
		{"extended stream in two transactions: the 200-byte object does not fit", testIdentity(0x83, 0), modbus.ReadDeviceIDExtended, []uint8{0x00, 0xFE}},
		// Object list sizes (ID, length, value): 0x00 24 bytes, 0x01 17,
		// 0x02 7, 0x04 14, 0x06 18, 0x20 17.
		{"basic stream segmented", testIdentity(0x81, 30), modbus.ReadDeviceIDBasic, []uint8{0x00, 0x01}},
		{"regular stream in three segments", testIdentity(0x02, 40), modbus.ReadDeviceIDRegular, []uint8{0x00, 0x01, 0x06}},
		{"extended asked of a basic server answers at its level", testIdentity(0x01, 0), modbus.ReadDeviceIDExtended, []uint8{0x00}},
		{"extended asked of a regular server answers at its level", testIdentity(0x82, 0), modbus.ReadDeviceIDExtended, []uint8{0x00}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: tt.identity})
			c := connectTo(t, s.Addr())

			r, err := c.ReadDeviceIdentification(context.Background(), tt.code)

			if err != nil {
				t.Fatalf("ReadDeviceIdentification: %v", err)
			}
			if want := identityObjects(tt.identity, tt.code); !equalObjects(r.Objects, want) {
				t.Errorf("objects %q, want %q", r.Objects, want)
			}
			if r.Conformity != modbus.ConformityLevel(tt.identity.Conformity) {
				t.Errorf("conformity %v, want %#02x", r.Conformity, tt.identity.Conformity)
			}
			var got []uint8
			for i, tr := range r.Transactions {
				if want := []byte{0x2B, 0x0E, byte(tt.code)}; !bytes.HasPrefix(tr.Request.PDU, want) || len(tr.Request.PDU) != 4 {
					t.Errorf("transaction %d: request % X", i+1, tr.Request.PDU)
				}
				got = append(got, tr.Request.PDU[3])
				if tr.Deviations != nil || tr.Response.PDU == nil || !timed(tr) {
					t.Errorf("transaction %d: deviations %v, response % X", i+1, tr.Deviations, tr.Response.PDU)
				}
			}
			if !slices.Equal(got, tt.wantObject) {
				t.Errorf("requested objects %#02x, want %#02x", got, tt.wantObject)
			}
			if n := s.Requests(); n != int64(len(tt.wantObject)) {
				t.Errorf("server received %d requests, want %d", n, len(tt.wantObject))
			}
		})
	}
}

func TestReadDeviceIdentification_objectLargerThanASegmentTripsTheLoopGuard(t *testing.T) {
	// Object 0xFE takes 202 bytes, more than the server's segments of 30:
	// it answers its request with no object and names 0xFE again.
	s := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity(0x83, 30)})
	c := connectTo(t, s.Addr())

	r, err := c.ReadDeviceIdentification(context.Background(), modbus.ReadDeviceIDExtended)

	wantTxError(t, err, true, modbus.ErrFieldValue)
	var got []uint8
	for _, tr := range r.Transactions {
		got = append(got, tr.Request.PDU[3])
	}
	if want := []uint8{0x00, 0x01, 0x04, 0x06, 0x20, 0x80, 0xFE}; !slices.Equal(got, want) || r.Objects != nil {
		t.Errorf("requested objects %#02x, objects %v; want %#02x and none", got, r.Objects, want)
	}
	if n := s.Requests(); n != 7 {
		t.Errorf("server received %d requests, want 7", n)
	}
}

func TestReadDeviceIdentificationObject_againstDeterministicServer(t *testing.T) {
	id := testIdentity(0x83, 0)
	s := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: id})
	c := connectTo(t, s.Addr())
	for _, oid := range []uint8{0x00, 0x02, 0x06, 0x20, 0x80, 0xFE} {
		t.Run(fmt.Sprintf("object %#02x", oid), func(t *testing.T) {
			r, err := c.ReadDeviceIdentificationObject(context.Background(), oid)

			if err != nil || r.Object == nil {
				t.Fatalf("ReadDeviceIdentificationObject = %+v, %v", r, err)
			}
			if r.Object.ID != oid || string(r.Object.Value) != id.Objects[oid] || r.Conformity != 0x83 || r.Deviations != nil {
				t.Errorf("object %+v, conformity %v, deviations %v", r.Object, r.Conformity, r.Deviations)
			}
			if want := []byte{0x2B, 0x0E, 0x04, oid}; !bytes.Equal(r.Request.PDU, want) {
				t.Errorf("request % X, want % X", r.Request.PDU, want)
			}
		})
	}
	// APP §6.21: individual access to an unknown object is exception 02.
	for _, oid := range []uint8{0x03, 0x05, 0x7F, 0xFF} {
		r, err := c.ReadDeviceIdentificationObject(context.Background(), oid)
		var ee *modbus.ExceptionError
		if !errors.As(err, &ee) || ee.Code != modbus.IllegalDataAddress || r.Object != nil {
			t.Errorf("object %#02x: %+v, %v; want exception 02 and no object", oid, r.Object, err)
		}
		wantTxError(t, err, true)
	}
}

func TestReadDeviceIdentification_exceptionResponses(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: 100})
	c := connectTo(t, s.Addr())

	r, err := c.ReadDeviceIdentification(context.Background(), modbus.ReadDeviceIDBasic)

	var ee *modbus.ExceptionError
	if !errors.As(err, &ee) || *ee != (modbus.ExceptionError{Function: 0x2B, Code: modbus.IllegalFunction}) {
		t.Fatalf("error = %v, want exception 01", err)
	}
	wantTxError(t, err, true)
	if r.Objects != nil || r.Conformity != 0 || len(r.Transactions) != 1 || !bytes.Equal(r.Transactions[0].Response.PDU, []byte{0xAB, 0x01}) {
		t.Errorf("result %+v, want one transaction with the raw exception and no objects", r)
	}
	o, err := c.ReadDeviceIdentificationObject(context.Background(), 0)
	if !errors.As(err, &ee) || ee.Code != modbus.IllegalFunction || o.Object != nil {
		t.Errorf("individual access: %+v, %v; want exception 01", o.Object, err)
	}
}

func TestReadDeviceIdentification_nonStreamCodesAreNeverSent(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity(0x83, 0)})
	c := connectTo(t, s.Addr())
	for _, code := range []modbus.ReadDeviceIDCode{0x00, modbus.ReadDeviceIDIndividual, 0x05, 0xFF} {
		r, err := c.ReadDeviceIdentification(context.Background(), code)
		wantTxError(t, err, false, modbus.ErrFieldValue)
		if r.Transactions != nil || r.Objects != nil {
			t.Errorf("code %#02x: result %+v", code, r)
		}
	}
	if n := s.Requests(); n != 0 {
		t.Errorf("server received %d requests, want none", n)
	}
}

func TestReadDeviceIdentification_notSentWhenNotConnectedOrCancelled(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity(0x83, 0)})
	c := newClient(t, s.Addr(), 0)
	r, err := c.ReadDeviceIdentification(context.Background(), modbus.ReadDeviceIDBasic)
	wantTxError(t, err, false, ErrNotConnected)
	if r.Transactions != nil {
		t.Errorf("transactions %v for an unsent request", r.Transactions)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.ReadDeviceIdentification(ctx, modbus.ReadDeviceIDRegular)
	wantTxError(t, err, false, context.Canceled)
	_, err = c.ReadDeviceIdentificationObject(ctx, 0)
	wantTxError(t, err, false, context.Canceled)
	if n := s.Requests(); n != 0 {
		t.Errorf("server received %d requests, want none", n)
	}
}

// devIDPDU builds a Read Device Identification response PDU from its
// fields; objects alternate between ID and value.
func devIDPDU(code, conformity, more, next byte, objects ...any) []byte {
	b := []byte{0x2B, 0x0E, code, conformity, more, next, byte(len(objects) / 2)}
	for i := 0; i < len(objects); i += 2 {
		v := objects[i+1].(string)
		b = append(append(b, byte(objects[i].(int)), byte(len(v))), v...)
	}
	return b
}

// streamDone is what ReadDeviceIdentification returned.
type streamDone struct {
	r   DeviceIdentificationResult
	err error
}

func goStream(ctx context.Context, c *Client, code modbus.ReadDeviceIDCode) <-chan streamDone {
	ch := make(chan streamDone, 1)
	go func() {
		r, err := c.ReadDeviceIdentification(ctx, code)
		ch <- streamDone{r, err}
	}()
	return ch
}

func waitStream(t *testing.T, ch <-chan streamDone) streamDone {
	t.Helper()
	select {
	case d := <-ch:
		return d
	case <-time.After(testTimeout):
		t.Fatal("ReadDeviceIdentification did not return")
		return streamDone{}
	}
}

func TestReadDeviceIdentification_loopGuardStopsTheStream(t *testing.T) {
	tests := []struct {
		name  string
		resps [][]byte
	}{
		{"next object ID 0 in the first response", [][]byte{
			devIDPDU(0x01, 0x01, 0xFF, 0x00, 0x00, "V"),
		}},
		{"server restarts at object 0 after the next object ID it named", [][]byte{
			devIDPDU(0x01, 0x01, 0xFF, 0x01, 0x00, "V"),
			devIDPDU(0x01, 0x01, 0xFF, 0x01, 0x00, "V"),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goStream(context.Background(), c, modbus.ReadDeviceIDBasic)
			for _, resp := range tt.resps {
				p.reply(p.readADU(), resp)
			}

			d := waitStream(t, done)

			wantTxError(t, d.err, true, modbus.ErrFieldValue)
			var pe *modbus.ProtocolError
			if !errors.As(d.err, &pe) || pe.Field != "next object ID" {
				t.Errorf("error %v, want the loop guard", d.err)
			}
			if d.r.Objects != nil || len(d.r.Transactions) != len(tt.resps) {
				t.Errorf("objects %v, %d transactions; want none and %d", d.r.Objects, len(d.r.Transactions), len(tt.resps))
			}
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Errorf("state %v, want connected", st.State)
			}
		})
	}
}

func TestReadDeviceIdentification_atMost256Transactions(t *testing.T) {
	// A server that names every object ID once as the next one, then 0.
	c, p := connected(t, 0)
	done := goStream(context.Background(), c, modbus.ReadDeviceIDExtended)
	for i := range 256 {
		req := p.readADU()
		if want := []byte{0x2B, 0x0E, 0x03, byte(i)}; !bytes.Equal(req.PDU, want) {
			t.Fatalf("request %d: % X, want % X", i+1, req.PDU, want)
		}
		p.reply(req, devIDPDU(0x03, 0x83, 0xFF, byte(i+1)))
	}

	d := waitStream(t, done)

	wantTxError(t, d.err, true, modbus.ErrFieldValue)
	if len(d.r.Transactions) != 256 {
		t.Errorf("%d transactions, want 256", len(d.r.Transactions))
	}
	p.expectSilence(50 * time.Millisecond)
}

func TestReadDeviceIdentification_failureWithinTheStream(t *testing.T) {
	first := devIDPDU(0x02, 0x02, 0xFF, 0x03, 0x00, "V", 0x01, "P", 0x02, "1")
	t.Run("malformed second response", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goStream(context.Background(), c, modbus.ReadDeviceIDRegular)
		p.reply(p.readADU(), first)
		bad := []byte{0x2B, 0x0E, 0x02, 0x02, 0x00, 0x00, 0x01, 0x03, 0x09, 'x'}
		p.reply(p.readADU(), bad)

		d := waitStream(t, done)

		wantTxError(t, d.err, true, modbus.ErrTruncated)
		if d.r.Objects != nil || len(d.r.Transactions) != 2 || !bytes.Equal(d.r.Transactions[1].Response.PDU, bad) {
			t.Errorf("result %+v, want both transactions and no objects", d.r)
		}
		p.expectSilence(50 * time.Millisecond)
	})
	t.Run("exception in the second transaction", func(t *testing.T) {
		c, p := connected(t, 0)
		done := goStream(context.Background(), c, modbus.ReadDeviceIDRegular)
		p.reply(p.readADU(), first)
		p.reply(p.readADU(), []byte{0xAB, 0x04})

		d := waitStream(t, done)

		var ee *modbus.ExceptionError
		if !errors.As(d.err, &ee) || ee.Code != modbus.ServerDeviceFailure || d.r.Objects != nil {
			t.Errorf("error %v, objects %v; want exception 04 and no objects", d.err, d.r.Objects)
		}
	})
	t.Run("timeout in the second transaction", func(t *testing.T) {
		c, p := connected(t, shortTimeout)
		done := goStream(context.Background(), c, modbus.ReadDeviceIDRegular)
		p.reply(p.readADU(), first)
		second := p.readADU()

		d := waitStream(t, done)

		wantTxError(t, d.err, true, ErrTimeout)
		if len(d.r.Transactions) != 2 || d.r.Transactions[1].Request.TransactionID != second.TransactionID || d.r.Objects != nil {
			t.Errorf("result %+v, want the timed-out transaction last and no objects", d.r)
		}
		p.expectSilence(50 * time.Millisecond)
	})
	t.Run("context ends between transactions", func(t *testing.T) {
		c, p := connected(t, 0)
		ctx, cancel := context.WithCancel(context.Background())
		done := goStream(ctx, c, modbus.ReadDeviceIDRegular)
		req := p.readADU()
		cancel()
		p.reply(req, first)

		d := waitStream(t, done)

		// Depending on whether the first response or the end of the
		// context is seen first, the first transaction fails after
		// sending or the second one is not sent; the stream ends either
		// way and sends nothing more.
		var te *TransactionError
		if !errors.As(d.err, &te) || !errors.Is(d.err, context.Canceled) || d.r.Objects != nil {
			t.Errorf("error %v, objects %v; want a *TransactionError for context.Canceled and no objects", d.err, d.r.Objects)
		}
		if len(d.r.Transactions) != 1 {
			t.Errorf("%d transactions, want only the first", len(d.r.Transactions))
		}
		p.expectSilence(50 * time.Millisecond)
	})
}

func TestReadDeviceIdentification_deviationsBelongToTheirTransaction(t *testing.T) {
	c, p := connected(t, 0)
	done := goStream(context.Background(), c, modbus.ReadDeviceIDBasic)
	p.reply(p.readADU(), devIDPDU(0x01, 0x01, 0xFF, 0x01, 0x00, "V"))
	// Wrong next object ID with More Follows 0x00, and ProductCode and
	// MajorMinorRevision missing at the end.
	p.reply(p.readADU(), devIDPDU(0x01, 0x01, 0x00, 0x09))

	d := waitStream(t, done)

	if d.err != nil || len(d.r.Transactions) != 2 || d.r.Objects == nil {
		t.Fatalf("result %+v, %v", d.r, d.err)
	}
	if d.r.Transactions[0].Deviations != nil {
		t.Errorf("first transaction deviations %v, want none", d.r.Transactions[0].Deviations)
	}
	var fields []string
	for _, dv := range d.r.Transactions[1].Deviations {
		fields = append(fields, dv.Field)
	}
	if want := []string{"next object ID", "basic device identification"}; !slices.Equal(fields, want) {
		t.Errorf("second transaction deviations %v, want fields %q", d.r.Transactions[1].Deviations, want)
	}
}

func TestReadDeviceIdentificationObject_malformedResponses(t *testing.T) {
	tests := []struct {
		name string
		resp []byte
		kind error
	}{
		{"another object", devIDPDU(0x04, 0x83, 0x00, 0x00, 0x01, "P"), modbus.ErrEcho},
		{"More Follows 0xFF", devIDPDU(0x04, 0x83, 0xFF, 0x05, 0x04, "N"), modbus.ErrFieldValue},
		{"two objects", devIDPDU(0x04, 0x83, 0x00, 0x00, 0x04, "N", 0x05, "M"), modbus.ErrFieldValue},
		{"stream code in the response", devIDPDU(0x01, 0x83, 0x00, 0x00, 0x04, "N"), modbus.ErrEcho},
		{"MEI type 0x0D", []byte{0x2B, 0x0D, 0x04, 0x83, 0x00, 0x00, 0x01, 0x04, 0x01, 'N'}, modbus.ErrEcho},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := make(chan struct{})
			var r DeviceObjectResult
			var err error
			go func() {
				defer close(done)
				r, err = c.ReadDeviceIdentificationObject(context.Background(), 0x04)
			}()
			p.reply(p.readADU(), tt.resp)
			select {
			case <-done:
			case <-time.After(testTimeout):
				t.Fatal("ReadDeviceIdentificationObject did not return")
			}

			wantTxError(t, err, true, tt.kind)
			if r.Object != nil || !bytes.Equal(r.Response.PDU, tt.resp) {
				t.Errorf("object %v, response % X; want none and the raw response", r.Object, r.Response.PDU)
			}
		})
	}
}
