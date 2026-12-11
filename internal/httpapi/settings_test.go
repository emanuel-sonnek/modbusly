package httpapi

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/session"
)

func TestAPI_patchSettings(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	e.enableWrites(cookie, conn.ID)
	path := "/api/v1/connections/" + conn.ID

	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: path, body: map[string]any{"unitId": 7}, cookie: cookie}), http.StatusOK, &c)
	if c.ID != conn.ID || c.UnitID != 7 || c.Host != conn.Host || c.Port != conn.Port || c.State != "connected" {
		t.Errorf("after PATCH unitId = %+v; want the same connection with unit 7, connected", c)
	}
	if c.WriteMode != "readOnly" {
		t.Errorf("write mode = %q, want readOnly after the unit identifier changed (ADR 0003)", c.WriteMode)
	}

	var h struct {
		Entries []historyEntryDTO `json:"entries"`
	}
	decodeJSON(t, e.do(request{method: http.MethodGet, path: path + "/history", cookie: cookie}), http.StatusOK, &h)
	last := h.Entries[len(h.Entries)-1]
	if last.Kind != "settingsChanged" || last.SettingsChange == nil || last.SettingsChange.From.UnitID != conn.UnitID ||
		last.SettingsChange.To.UnitID != 7 || !last.SettingsChange.WriteModeReset || last.Error != nil {
		t.Errorf("last history entry = %+v (%+v); want the change from unit %d to 7 with the write mode reset", last, last.SettingsChange, conn.UnitID)
	}

	e.enableWrites(cookie, conn.ID)
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: path, body: map[string]any{"name": "  Pump  ", "responseTimeoutMs": 4000}, cookie: cookie}), http.StatusOK, &c)
	if c.Name == nil || *c.Name != "Pump" || c.ResponseTimeoutMs != 4000 || c.WriteMode != "enabled" {
		t.Errorf("after PATCH name and timeout = %+v; want the trimmed name, the timeout and writes still enabled", c)
	}
}

func TestAPI_patchReads(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	if conn.Reads == nil || len(conn.Reads) != 0 {
		t.Fatalf("a new connection has reads %#v, want []", conn.Reads)
	}
	path := "/api/v1/connections/" + conn.ID
	reads := []map[string]any{
		{"label": "Device name", "table": "holdingRegisters", "address": 52, "quantity": 10},
		{"label": "Status", "table": "coils", "address": 0, "quantity": 16},
	}

	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: path, body: map[string]any{"reads": reads}, cookie: cookie}), http.StatusOK, &c)
	if len(c.Reads) != 2 || c.Reads[0] != (readDTO{Label: "Device name", Table: "holdingRegisters", Address: 52, Quantity: 10}) {
		t.Errorf("reads after PATCH = %+v", c.Reads)
	}
	decodeJSON(t, e.do(request{method: http.MethodGet, path: path, cookie: cookie}), http.StatusOK, &c)
	if len(c.Reads) != 2 {
		t.Errorf("reads after GET = %+v, want both kept", c.Reads)
	}

	tests := []struct {
		name, body, code, field string
	}{
		{"126 registers", `{"reads":[{"label":"A","table":"inputRegisters","address":0,"quantity":126}]}`, "invalid_field", "reads[0].quantity"},
		{"a duplicate label", `{"reads":[{"label":"A","table":"coils","address":0,"quantity":1},{"label":"a","table":"coils","address":1,"quantity":1}]}`, "invalid_field", "reads[1].label"},
		{"no quantity", `{"reads":[{"label":"A","table":"coils","address":0}]}`, "missing_field", "reads[0].quantity"},
		{"invalid reads with a write mode", `{"writeMode":"enabled","reads":[{"label":"","table":"coils","address":0,"quantity":1}]}`, "invalid_field", "reads[0].label"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := wantProblem(t, e.do(request{method: http.MethodPatch, path: path, body: tt.body, cookie: cookie}), http.StatusBadRequest, tt.code)
			if d.Field != tt.field {
				t.Errorf("field = %q (%s), want %q", d.Field, d.Detail, tt.field)
			}
		})
	}
	decodeJSON(t, e.do(request{method: http.MethodGet, path: path, cookie: cookie}), http.StatusOK, &c)
	if len(c.Reads) != 2 || c.WriteMode != "readOnly" {
		t.Errorf("after refused PATCHes = %+v; want the two reads and read-only", c)
	}

	decodeJSON(t, e.do(request{method: http.MethodPatch, path: path, body: `{"reads":[]}`, cookie: cookie}), http.StatusOK, &c)
	if c.Reads == nil || len(c.Reads) != 0 {
		t.Errorf("reads after PATCH [] = %#v, want []", c.Reads)
	}
	if got := e.modbus.Requests(); got != 0 {
		t.Errorf("Modbus server received %d requests, want 0", got)
	}
	if _, err := os.Stat(e.devices.Path()); !os.IsNotExist(err) {
		t.Errorf("connection reads wrote the device file (%v)", err)
	}
}

func TestAPI_patchSettingsRefusals(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	path := "/api/v1/connections/" + conn.ID
	tests := []struct {
		name, body, field string
	}{
		{"settings together with a write mode", `{"unitId":7,"writeMode":"enabled"}`, "writeMode"},
		{"port 0", `{"port":0}`, "port"},
		{"unit identifier 256", `{"unitId":256}`, "unitId"},
		{"a host with a space", `{"host":"plc 1"}`, "host"},
		{"a connect timeout of 50 ms", `{"connectTimeoutMs":50}`, "connectTimeoutMs"},
		{"a name with a control character", `{"name":"a\u0007b"}`, "name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := wantProblem(t, e.do(request{method: http.MethodPatch, path: path, body: tt.body, cookie: cookie}), http.StatusBadRequest, "invalid_field")
			if d.Field != tt.field {
				t.Errorf("field = %q (%s), want %q", d.Field, d.Detail, tt.field)
			}
		})
	}
	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: path, cookie: cookie}), http.StatusOK, &c)
	if c.UnitID != conn.UnitID || c.Port != conn.Port || c.WriteMode != "readOnly" || c.State != "connected" {
		t.Errorf("after refused PATCHes = %+v, want the connection unchanged", c)
	}
}

func TestAPI_patchSettingsToAnEndpointThatRefuses(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	// A port nobody listens on: the attempt fails, the connection stays.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: "/api/v1/connections/" + conn.ID, body: `{"port":` + strconv.Itoa(port) + `}`, cookie: cookie}), http.StatusOK, &c)
	if c.ID != conn.ID || c.Port != port || c.State != "disconnected" || c.LastError == nil || *c.LastError == "" {
		t.Errorf("after PATCH to a closed port = %+v; want the connection kept, disconnected, with the cause", c)
	}
}
