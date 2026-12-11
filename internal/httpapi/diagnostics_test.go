package httpapi

import (
	"encoding/hex"
	"net/http"
	"strconv"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
	"github.com/emanuel-sonnek/modbusly/internal/session"
)

func TestAPI_deviceIdentification(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	// Read-only: device identification is a read.
	id := e.openConnection(cookie).ID
	path := "/api/v1/connections/" + id + "/device-identification"

	t.Run("stream access", func(t *testing.T) {
		var r deviceIDResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: map[string]any{"readDeviceIdCode": 2}}), http.StatusOK, &r)
		if r.Error != nil || r.Conformity == nil || r.Conformity.Level != 0x82 || r.Conformity.Category != "regular" || !r.Conformity.IndividualAccess {
			t.Fatalf("answer = %+v, want conformity 0x82", r)
		}
		if r.ObjectID != nil || r.ReadDeviceIDCode != 2 || len(r.Transactions) != 1 || r.HistoryID == 0 {
			t.Errorf("answer = %+v", r)
		}
		want := []struct {
			id       int
			name     string
			category string
			text     string
		}{{0, "VendorName", "basic", "Modbusly"}, {1, "ProductCode", "basic", "MBT"}, {2, "MajorMinorRevision", "basic", "1.0"}, {4, "ProductName", "regular", ""}}
		if len(r.Objects) != len(want) {
			t.Fatalf("objects = %+v, want %d", r.Objects, len(want))
		}
		for i, w := range want {
			o := r.Objects[i]
			if o.ID != w.id || o.Name != w.name || o.Category != w.category {
				t.Errorf("object %d = %+v, want %+v", i, o, w)
			}
			if w.text == "" {
				// "Test\tserver": a control character, so hexadecimal only.
				if o.Text != nil || o.Hex != hex.EncodeToString([]byte("Test\tserver")) {
					t.Errorf("object %d = %+v, want only its hexadecimal value", i, o)
				}
			} else if o.Text == nil || *o.Text != w.text || o.Hex != hex.EncodeToString([]byte(w.text)) {
				t.Errorf("object %d = %+v, want text %q", i, o, w.text)
			}
		}
	})

	t.Run("individual access to an unknown object is exception 02", func(t *testing.T) {
		var r deviceIDResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: map[string]any{"readDeviceIdCode": 4, "objectId": 0x80}}), http.StatusOK, &r)
		if r.Error == nil || r.Error.Code != "exception" || *r.Error.ExceptionCode != 2 || r.Objects != nil || r.Conformity != nil || *r.ObjectID != 0x80 {
			t.Fatalf("answer = %+v, want exception 02 without objects", r)
		}
	})

	t.Run("a device without identification answers exception 01", func(t *testing.T) {
		e.modbus = modbustest.NewServer(t, modbustest.Config{Size: 100})
		other := e.openConnection(cookie).ID
		var r deviceIDResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + other + "/device-identification", cookie: cookie, body: map[string]any{"readDeviceIdCode": 1}}), http.StatusOK, &r)
		if r.Error == nil || r.Error.Code != "exception" || *r.Error.ExceptionCode != 1 || *r.Error.ExceptionName != "Illegal Function" {
			t.Fatalf("error = %+v, want exception 01", r.Error)
		}
	})
}

func TestAPI_history(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	if conn.Trace {
		t.Fatal("tracing is on for a new connection, want off")
	}
	c := "/api/v1/connections/" + conn.ID

	var patched connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: c, cookie: cookie, body: map[string]any{"trace": true}}), http.StatusOK, &patched)
	if !patched.Trace || patched.WriteMode != "readOnly" {
		t.Fatalf("connection after PATCH = %+v, want tracing on and still read-only", patched)
	}
	var read readResponseDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: c + "/read", cookie: cookie, body: map[string]any{"functionCode": 3, "address": 99, "quantity": 2}}), http.StatusOK, &read)
	var devid deviceIDResponseDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: c + "/device-identification", cookie: cookie, body: map[string]any{"readDeviceIdCode": 1}}), http.StatusOK, &devid)

	var h historyDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: c + "/history", cookie: cookie}), http.StatusOK, &h)
	if !h.Trace || h.Size != session.DefaultLimits.HistorySize || h.Dropped != 0 || len(h.Entries) != 3 {
		t.Fatalf("history = %+v, want 3 entries with tracing on", h)
	}
	connect, r, d := h.Entries[0], h.Entries[1], h.Entries[2]
	if connect.Kind != "connect" || connect.Error != nil || connect.FunctionCode != nil || len(connect.Transactions) != 0 {
		t.Errorf("connect entry = %+v", connect)
	}
	if r.ID != read.HistoryID || r.Kind != "read" || *r.FunctionCode != 3 || *r.FunctionName != "Read Holding Registers" ||
		*r.Address != 99 || *r.Quantity != 2 || r.Error == nil || *r.Error.ExceptionCode != 2 || r.Outcome != nil || !r.Traced {
		t.Errorf("read entry = %+v, want the exception 02 read with ID %d", r, read.HistoryID)
	}
	if d.ID != devid.HistoryID || d.Kind != "deviceIdentification" || *d.FunctionCode != 0x2B || *d.ReadDeviceIDCode != 1 || d.ObjectID != nil || d.Error != nil {
		t.Errorf("device identification entry = %+v", d)
	}

	// The list leaves the frames out; each entry has them, and they are the
	// bytes the server received and sent.
	wire := e.modbus.Exchanges()
	if len(wire) != 2 {
		t.Fatalf("server saw %d exchanges, want 2", len(wire))
	}
	for i, entry := range h.Entries[1:] {
		if tx := entry.Transactions[0]; tx.Request != nil || tx.Response != nil || tx.RequestFields != nil || tx.RoundTripMicros == nil {
			t.Errorf("%s in the list = %+v, want timing without frames or fields", entry.Kind, tx)
		}
		var detail historyEntryDTO
		decodeJSON(t, e.do(request{method: http.MethodGet, path: c + "/history/" + strconv.FormatUint(entry.ID, 10), cookie: cookie}), http.StatusOK, &detail)
		tx := detail.Transactions[0]
		if tx.Request == nil || *tx.Request != hex.EncodeToString(wire[i].Request) || tx.Response == nil || *tx.Response != hex.EncodeToString(wire[i].Response) {
			t.Errorf("%s frames %v / %v, want %x / %x", entry.Kind, tx.Request, tx.Response, wire[i].Request, wire[i].Response)
		}
	}

	var detail historyEntryDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: c + "/history/" + strconv.FormatUint(read.HistoryID, 10), cookie: cookie}), http.StatusOK, &detail)
	if *detail.Transactions[0].Request != *read.Transaction.Request {
		t.Error("history request differs from the read's transaction")
	}
	tx := detail.Transactions[0]
	if len(tx.RequestFields) != 7 || tx.RequestFields[0].Name != "Transaction identifier" || tx.RequestFields[5].Value != "99 (0x0063)" {
		t.Errorf("request fields = %+v", tx.RequestFields)
	}
	last := tx.ResponseFields[len(tx.ResponseFields)-1]
	if last.Name != "Exception code" || last.Value != "0x02: Illegal Data Address" || last.Spec != "APP §7" || last.Problem != nil {
		t.Errorf("last response field = %+v", last)
	}

	// History requests send nothing to the device.
	before := e.modbus.Requests()
	decodeJSON(t, e.do(request{method: http.MethodDelete, path: c + "/history", cookie: cookie}), http.StatusNoContent, nil)
	decodeJSON(t, e.do(request{method: http.MethodGet, path: c + "/history", cookie: cookie}), http.StatusOK, &h)
	if len(h.Entries) != 0 {
		t.Errorf("history after DELETE has %d entries, want 0", len(h.Entries))
	}
	wantProblem(t, e.do(request{method: http.MethodGet, path: c + "/history/1", cookie: cookie}), http.StatusNotFound, "history_entry_not_found")
	if n := e.modbus.Requests(); n != before {
		t.Errorf("server received %d requests from history calls, want 0", n-before)
	}

	// Without tracing, entries keep no frames.
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: c, cookie: cookie, body: map[string]any{"trace": false}}), http.StatusOK, &patched)
	decodeJSON(t, e.do(request{method: http.MethodPost, path: c + "/read", cookie: cookie, body: map[string]any{"functionCode": 1, "address": 0, "quantity": 1}}), http.StatusOK, &read)
	var untraced historyEntryDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: c + "/history/" + strconv.FormatUint(read.HistoryID, 10), cookie: cookie}), http.StatusOK, &untraced)
	if tx := untraced.Transactions[0]; untraced.Traced || tx.Request != nil || tx.Response != nil || tx.RequestFields != nil || tx.RoundTripMicros == nil {
		t.Errorf("untraced entry = %+v, want timing without frames", untraced)
	}
}

func TestAPI_patchSetsWriteModeAndTraceTogether(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	id := e.openConnection(cookie).ID
	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: "/api/v1/connections/" + id, cookie: cookie, body: map[string]any{"writeMode": "enabled", "trace": true}}), http.StatusOK, &c)
	if c.WriteMode != "enabled" || !c.Trace {
		t.Errorf("connection = %+v, want writes enabled and tracing on", c)
	}
}

func TestAPI_statusReportsTheHistorySize(t *testing.T) {
	e := newEnv(t, session.Limits{HistorySize: 50})
	var s statusDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/status", cookie: e.login()}), http.StatusOK, &s)
	if s.Limits.HistorySize != 50 {
		t.Errorf("historySize = %d, want 50", s.Limits.HistorySize)
	}
}
