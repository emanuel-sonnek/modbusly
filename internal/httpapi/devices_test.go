package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/session"
)

func deviceBody() map[string]any {
	return map[string]any{
		"name":   "Boiler room meter",
		"host":   "192.0.2.10",
		"unitId": 1,
		"reads": []map[string]any{
			{"label": "Voltages", "table": "inputRegisters", "address": 0, "quantity": 6},
			{"label": "Device name", "table": "holdingRegisters", "address": 52, "quantity": 10},
		},
	}
}

func TestAPI_deviceLifecycle(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()

	var list deviceListDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices", cookie: cookie}), http.StatusOK, &list)
	if list.Devices == nil || len(list.Devices) != 0 {
		t.Fatalf("devices = %#v, want an empty list", list.Devices)
	}

	rec := e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie})
	var p deviceDTO
	decodeJSON(t, rec, http.StatusCreated, &p)
	if loc := rec.Header().Get("Location"); loc != "/api/v1/devices/"+p.ID {
		t.Errorf("Location = %q, want the device's URL", loc)
	}
	if !device.ValidID(p.ID) || p.Port != 502 || p.ConnectTimeoutMs != 3000 || p.ResponseTimeoutMs != 2000 ||
		len(p.Reads) != 2 || p.Reads[1] != (readDTO{Label: "Device name", Table: "holdingRegisters", Address: 52, Quantity: 10}) ||
		!strings.HasSuffix(p.CreatedAt, "Z") || len(p.CreatedAt) != len("2026-10-29T12:00:00.000Z") {
		t.Errorf("created device = %+v; want the defaults, the saved reads and timestamps with milliseconds", p)
	}

	var got deviceDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices/" + p.ID, cookie: cookie}), http.StatusOK, &got)
	if got.ID != p.ID || got.Name != "Boiler room meter" {
		t.Errorf("GET = %+v, want the created device", got)
	}

	changed := deviceBody()
	changed["port"] = 1502
	changed["reads"] = []map[string]any{}
	var u deviceDTO
	decodeJSON(t, e.do(request{method: http.MethodPut, path: "/api/v1/devices/" + p.ID, body: changed, cookie: cookie}), http.StatusOK, &u)
	if u.Port != 1502 || len(u.Reads) != 0 || u.Reads == nil || u.CreatedAt != p.CreatedAt {
		t.Errorf("PUT = %+v; want port 1502, an empty list of saved reads and the creation time kept", u)
	}

	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices", cookie: cookie}), http.StatusOK, &list)
	if len(list.Devices) != 1 || list.Devices[0].Port != 1502 {
		t.Errorf("list = %+v, want the updated device", list.Devices)
	}

	// Devices are on this machine, not in the session: another session
	// sees them too.
	other := e.login()
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices/" + p.ID, cookie: other}), http.StatusOK, &got)

	rec = e.do(request{method: http.MethodDelete, path: "/api/v1/devices/" + p.ID, cookie: cookie})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("DELETE = %d %q, want 204 without a body", rec.Code, rec.Body)
	}
	wantProblem(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices/" + p.ID, cookie: cookie}), http.StatusNotFound, "device_not_found")
	wantProblem(t, e.do(request{method: http.MethodDelete, path: "/api/v1/devices/" + p.ID, cookie: cookie}), http.StatusNotFound, "device_not_found")

	if got := e.modbus.Requests(); got != 0 {
		t.Errorf("Modbus server received %d requests from device operations, want 0", got)
	}
}

// listDevices answers GET /api/v1/devices for the session of cookie.
func listDevices(t *testing.T, e *testEnv, cookie *http.Cookie) deviceListDTO {
	t.Helper()
	var list deviceListDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices", cookie: cookie}), http.StatusOK, &list)
	return list
}

func TestAPI_deviceListNamesTheFile(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()

	t.Run("names the absolute path before the first save", func(t *testing.T) {
		list := listDevices(t, e, cookie)
		if list.File != e.devices.Path() || !filepath.IsAbs(list.File) || filepath.Base(list.File) != device.FileName {
			t.Errorf("file = %q, want the store's absolute path %q", list.File, e.devices.Path())
		}
		if _, err := os.Stat(list.File); !os.IsNotExist(err) {
			t.Errorf("listing created the device file (stat error %v); want nothing on disk", err)
		}
	})
	t.Run("names the file the devices are saved in", func(t *testing.T) {
		decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie}), http.StatusCreated, nil)
		list := listDevices(t, e, cookie)
		data, err := os.ReadFile(list.File)
		if err != nil {
			t.Fatalf("read the named file: %v", err)
		}
		if !strings.Contains(string(data), "Boiler room meter") {
			t.Errorf("the named file does not hold the saved device:\n%s", data)
		}
	})
	t.Run("cannot be set by a request", func(t *testing.T) {
		body := deviceBody()
		body["name"] = "Other"
		body["file"] = filepath.Join(t.TempDir(), "elsewhere.json")
		wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: body, cookie: cookie}), http.StatusBadRequest, "unknown_field")
		list := listDevices(t, e, cookie)
		if list.File != e.devices.Path() || len(list.Devices) != 1 {
			t.Errorf("list = %d devices in %q, want 1 in the store's file", len(list.Devices), list.File)
		}
	})
	t.Run("needs a session", func(t *testing.T) {
		rec := e.do(request{method: http.MethodGet, path: "/api/v1/devices"})
		if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), device.FileName) {
			t.Errorf("without a session = %d %s, want 401 without the path", rec.Code, rec.Body)
		}
	})
}

func TestAPI_deviceFileHoldsOnlyWhatWasSaved(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + conn.ID + "/read", body: map[string]any{"functionCode": 3, "address": 0, "quantity": 2}, cookie: cookie}), http.StatusOK, nil)
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie}), http.StatusCreated, nil)

	data, err := os.ReadFile(e.devices.Path())
	if err != nil {
		t.Fatal(err)
	}
	file := string(data)
	for _, secret := range []string{testToken, cookie.Value, conn.ID, e.modbus.Addr(), "writeMode", "registers"} {
		if strings.Contains(file, secret) {
			t.Errorf("the device file contains %q:\n%s", secret, file)
		}
	}
}

func TestAPI_invalidDevices(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	with := func(key string, value any) map[string]any {
		b := deviceBody()
		if value == nil {
			delete(b, key)
		} else {
			b[key] = value
		}
		return b
	}
	read := func(fields map[string]any) map[string]any {
		return with("reads", []map[string]any{{"label": "A", "table": "coils", "address": 1, "quantity": 1}, fields})
	}
	tests := []struct {
		name   string
		body   any
		status int
		code   string
		field  string
	}{
		{"no name", with("name", nil), http.StatusBadRequest, "missing_field", "name"},
		{"no host", with("host", nil), http.StatusBadRequest, "missing_field", "host"},
		{"no unit identifier", with("unitId", nil), http.StatusBadRequest, "missing_field", "unitId"},
		{"an empty name", with("name", "   "), http.StatusBadRequest, "invalid_field", "name"},
		{"a name with a line break", with("name", "a\nb"), http.StatusBadRequest, "invalid_field", "name"},
		{"an invalid host", with("host", "plc 1"), http.StatusBadRequest, "invalid_field", "host"},
		{"port 0", with("port", 0), http.StatusBadRequest, "invalid_field", "port"},
		{"unit identifier 256", with("unitId", 256), http.StatusBadRequest, "invalid_field", "unitId"},
		{"a response timeout of 50 ms", with("responseTimeoutMs", 50), http.StatusBadRequest, "invalid_field", "responseTimeoutMs"},
		{"a saved read without a label", read(map[string]any{"table": "coils", "address": 2, "quantity": 1}), http.StatusBadRequest, "missing_field", "reads[1].label"},
		{"a saved read without a table", read(map[string]any{"label": "B", "address": 2, "quantity": 1}), http.StatusBadRequest, "missing_field", "reads[1].table"},
		{"a saved read without an address", read(map[string]any{"label": "B", "table": "coils", "quantity": 1}), http.StatusBadRequest, "missing_field", "reads[1].address"},
		{"a saved read without a quantity", read(map[string]any{"label": "B", "table": "coils", "address": 2}), http.StatusBadRequest, "missing_field", "reads[1].quantity"},
		{"a saved read at address 70000", read(map[string]any{"label": "B", "table": "coils", "address": 70000, "quantity": 1}), http.StatusBadRequest, "invalid_field", "reads[1].address"},
		{"a saved read of 126 registers", read(map[string]any{"label": "B", "table": "holdingRegisters", "address": 0, "quantity": 126}), http.StatusBadRequest, "invalid_field", "reads[1].quantity"},
		{"a saved read of 2001 coils", read(map[string]any{"label": "B", "table": "coils", "address": 0, "quantity": 2001}), http.StatusBadRequest, "invalid_field", "reads[1].quantity"},
		{"a saved read beyond the last address", read(map[string]any{"label": "B", "table": "holdingRegisters", "address": 65530, "quantity": 10}), http.StatusBadRequest, "invalid_field", "reads[1].quantity"},
		{"a saved read of an unknown table", read(map[string]any{"label": "B", "table": "registers", "address": 2, "quantity": 1}), http.StatusBadRequest, "invalid_field", "reads[1].table"},
		{"a duplicate label", read(map[string]any{"label": "a", "table": "coils", "address": 2, "quantity": 1}), http.StatusBadRequest, "invalid_field", "reads[1].label"},
		{"points instead of saved reads", with("points", []map[string]any{}), http.StatusBadRequest, "unknown_field", "points"},
		{"an unknown field", with("writeMode", "enabled"), http.StatusBadRequest, "unknown_field", "writeMode"},
		{"an unknown field of a saved read", read(map[string]any{"label": "B", "table": "coils", "address": 2, "quantity": 1, "writable": true}), http.StatusBadRequest, "unknown_field", "writable"},
		{"a string port", with("port", "502"), http.StatusBadRequest, "invalid_field", "port"},
		{"not JSON", "{", http.StatusBadRequest, "invalid_json", ""},
		{"too large", `{"name":"` + strings.Repeat("a", MaxBodyBytes) + `"}`, http.StatusRequestEntityTooLarge, "body_too_large", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, method := range []string{http.MethodPost, http.MethodPut} {
				path := "/api/v1/devices"
				if method == http.MethodPut {
					path += "/" + strings.Repeat("0", 32)
				}
				d := wantProblem(t, e.do(request{method: method, path: path, body: tt.body, cookie: cookie}), tt.status, tt.code)
				if d.Field != tt.field {
					t.Errorf("%s: field = %q (%s), want %q", method, d.Field, d.Detail, tt.field)
				}
			}
		})
	}
	if all, err := e.devices.List(); err != nil || len(all) != 0 {
		t.Errorf("devices after invalid requests = %v, %v; want none", all, err)
	}
	wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie, contentType: "text/plain"}), http.StatusUnsupportedMediaType, "unsupported_media_type")
}

func TestAPI_deviceConflictsAndUnknownIDs(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie}), http.StatusCreated, nil)

	same := deviceBody()
	same["name"] = "BOILER ROOM METER"
	d := wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: same, cookie: cookie}), http.StatusConflict, "device_name_taken")
	if d.Field != "name" {
		t.Errorf("field = %q, want name", d.Field)
	}

	for _, id := range []string{strings.Repeat("0", 32), "not-an-id", strings.Repeat("A", 32)} {
		wantProblem(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices/" + id, cookie: cookie}), http.StatusNotFound, "device_not_found")
		wantProblem(t, e.do(request{method: http.MethodPut, path: "/api/v1/devices/" + id, body: deviceBody(), cookie: cookie}), http.StatusNotFound, "device_not_found")
		wantProblem(t, e.do(request{method: http.MethodDelete, path: "/api/v1/devices/" + id, cookie: cookie}), http.StatusNotFound, "device_not_found")
	}
	rec := e.do(request{method: http.MethodPatch, path: "/api/v1/devices/" + strings.Repeat("0", 32), body: deviceBody(), cookie: cookie})
	wantProblem(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD, PUT, DELETE" {
		t.Errorf("Allow = %q, want GET, HEAD, PUT, DELETE", allow)
	}
}

func TestAPI_devicesUnavailable(t *testing.T) {
	t.Run("without a configuration directory", func(t *testing.T) {
		e := newEnv(t, session.Limits{})
		e.handler = NewHandler(Config{Policy: mustPolicy(t), Sessions: e.sessions, Manager: e.manager, UI: http.NotFoundHandler()})
		cookie := e.login()
		for _, r := range []request{
			{method: http.MethodGet, path: "/api/v1/devices"},
			{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody()},
			{method: http.MethodGet, path: "/api/v1/devices/" + strings.Repeat("0", 32)},
		} {
			r.cookie = cookie
			d := wantProblem(t, e.do(r), http.StatusServiceUnavailable, "devices_unavailable")
			if !strings.Contains(d.Detail, "--config-dir") {
				t.Errorf("detail = %q, want a hint at --config-dir", d.Detail)
			}
		}
		// Connections still work, but cannot refer to a device.
		e.openConnection(cookie)
		body := e.openSettings()
		body["deviceId"] = strings.Repeat("0", 32)
		wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: body, cookie: cookie}), http.StatusServiceUnavailable, "devices_unavailable")
	})
	t.Run("with a corrupt file, which is left as it is", func(t *testing.T) {
		e := newEnv(t, session.Limits{})
		cookie := e.login()
		if err := os.MkdirAll(filepath.Dir(e.devices.Path()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(e.devices.Path(), []byte(`{"schemaVersion":9}`), 0o600); err != nil {
			t.Fatal(err)
		}
		d := wantProblem(t, e.do(request{method: http.MethodGet, path: "/api/v1/devices", cookie: cookie}), http.StatusServiceUnavailable, "devices_unavailable")
		if !strings.Contains(d.Detail, "schemaVersion 9 is not supported") {
			t.Errorf("detail = %q, want the reason", d.Detail)
		}
		wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie}), http.StatusServiceUnavailable, "devices_unavailable")
		data, _ := os.ReadFile(e.devices.Path())
		if string(data) != `{"schemaVersion":9}` {
			t.Errorf("the file was changed to %s", data)
		}
	})
}

func TestAPI_connectionNameAndDeviceReference(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	var p deviceDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie}), http.StatusCreated, &p)

	body := e.openSettings()
	body["name"] = "  Boiler room  "
	body["deviceId"] = p.ID
	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: body, cookie: cookie}), http.StatusCreated, &c)
	if c.Name == nil || *c.Name != "Boiler room" || c.DeviceID == nil || *c.DeviceID != p.ID || c.WriteMode != "readOnly" {
		t.Errorf("connection = %+v; want the trimmed name, the device reference and read-only", c)
	}

	// Deleting the device leaves the open connection as it is.
	decodeJSON(t, e.do(request{method: http.MethodDelete, path: "/api/v1/devices/" + p.ID, cookie: cookie}), http.StatusNoContent, nil)
	var again connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections/" + c.ID, cookie: cookie}), http.StatusOK, &again)
	if again.State != "connected" || again.Host != c.Host || again.DeviceID == nil {
		t.Errorf("connection after deleting its device = %+v, want it unchanged", again)
	}

	plain := e.openConnection(cookie)
	if plain.Name != nil || plain.DeviceID != nil {
		t.Errorf("connection without name = %+v; want null name and device reference", plain)
	}

	tests := []struct {
		name, key string
		value     any
		status    int
		code      string
	}{
		{"an unknown device", "deviceId", strings.Repeat("0", 32), http.StatusBadRequest, "invalid_field"},
		{"a malformed device ID", "deviceId", "../x", http.StatusBadRequest, "invalid_field"},
		{"a name of 65 characters", "name", strings.Repeat("n", 65), http.StatusBadRequest, "invalid_field"},
		{"a name with a control character", "name", "a\u0007b", http.StatusBadRequest, "invalid_field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := e.openSettings()
			b[tt.key] = tt.value
			d := wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: b, cookie: cookie}), tt.status, tt.code)
			if d.Field != tt.key {
				t.Errorf("field = %q, want %q", d.Field, tt.key)
			}
		})
	}
}

func TestAPI_patchDeviceReference(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	var d deviceDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/devices", body: deviceBody(), cookie: cookie}), http.StatusCreated, &d)
	conn := e.openConnection(cookie)
	path := "/api/v1/connections/" + conn.ID

	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: path, body: map[string]any{"deviceId": d.ID}, cookie: cookie}), http.StatusOK, &c)
	if c.DeviceID == nil || *c.DeviceID != d.ID || c.Host != conn.Host || c.WriteMode != "readOnly" {
		t.Errorf("after PATCH deviceId = %+v; want the reference and nothing else changed", c)
	}
	decodeJSON(t, e.do(request{method: http.MethodGet, path: path, cookie: cookie}), http.StatusOK, &c)
	if c.DeviceID == nil || *c.DeviceID != d.ID {
		t.Errorf("GET after PATCH = %+v, want the reference kept", c)
	}
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: path, body: `{"deviceId":null}`, cookie: cookie}), http.StatusOK, &c)
	if c.DeviceID != nil {
		t.Errorf("after PATCH deviceId null = %+v, want no reference", c.DeviceID)
	}

	tests := []struct {
		name string
		body string
	}{
		{"an unknown device", `{"deviceId":"` + strings.Repeat("0", 32) + `"}`},
		{"a malformed ID", `{"deviceId":"../x"}`},
		{"a number", `{"deviceId":5}`},
		{"an unknown device with a write mode, which stays unchanged", `{"writeMode":"enabled","deviceId":"` + strings.Repeat("0", 32) + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := wantProblem(t, e.do(request{method: http.MethodPatch, path: path, body: tt.body, cookie: cookie}), http.StatusBadRequest, "invalid_field")
			if d.Field != "deviceId" {
				t.Errorf("field = %q, want deviceId", d.Field)
			}
		})
	}
	decodeJSON(t, e.do(request{method: http.MethodGet, path: path, cookie: cookie}), http.StatusOK, &c)
	if c.WriteMode != "readOnly" || c.DeviceID != nil {
		t.Errorf("after refused PATCHes = %+v; want read-only and no reference", c)
	}
	wantProblem(t, e.do(request{method: http.MethodPatch, path: "/api/v1/connections/" + strings.Repeat("0", 32), body: map[string]any{"deviceId": d.ID}, cookie: cookie}), http.StatusNotFound, "connection_not_found")
	if got := e.modbus.Requests(); got != 0 {
		t.Errorf("Modbus server received %d requests, want 0", got)
	}
}

func TestAPI_recentConnections(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	var list recentListDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/recent-connections", cookie: cookie}), http.StatusOK, &list)
	if list.Recent == nil || len(list.Recent) != 0 {
		t.Fatalf("recent = %#v, want an empty list", list.Recent)
	}

	body := e.openSettings()
	body["name"] = "Meter"
	body["writeMode"] = "enabled"
	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: body, cookie: cookie}), http.StatusCreated, &c)
	decodeJSON(t, e.do(request{method: http.MethodDelete, path: "/api/v1/connections/" + c.ID, cookie: cookie}), http.StatusNoContent, nil)

	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/recent-connections", cookie: cookie}), http.StatusOK, &list)
	if len(list.Recent) != 1 {
		t.Fatalf("recent = %+v, want the closed connection", list.Recent)
	}
	r := list.Recent[0]
	if r.Name == nil || *r.Name != "Meter" || r.DeviceID != nil || r.Host != c.Host || r.Port != c.Port || r.UnitID != 1 ||
		r.ConnectTimeoutMs != 3000 || r.ResponseTimeoutMs != 2000 || r.UsedAt == "" {
		t.Errorf("recent entry = %+v", r)
	}
	raw := e.do(request{method: http.MethodGet, path: "/api/v1/recent-connections", cookie: cookie}).Body.String()
	if strings.Contains(raw, "writeMode") || strings.Contains(raw, c.ID) {
		t.Errorf("recent connections carry a write mode or connection ID: %s", raw)
	}

	other := e.login()
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/recent-connections", cookie: other}), http.StatusOK, &list)
	if len(list.Recent) != 0 {
		t.Errorf("another session sees %+v, want none", list.Recent)
	}

	rec := e.do(request{method: http.MethodDelete, path: "/api/v1/recent-connections", cookie: cookie})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want 204", rec.Code)
	}
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/recent-connections", cookie: cookie}), http.StatusOK, &list)
	if len(list.Recent) != 0 {
		t.Errorf("recent after DELETE = %+v, want none", list.Recent)
	}
	if _, err := os.Stat(e.devices.Path()); !os.IsNotExist(err) {
		t.Errorf("recent connections wrote the device file (%v)", err)
	}
}

func mustPolicy(t *testing.T) *access.Policy {
	t.Helper()
	p, err := access.NewPolicy(7502, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
