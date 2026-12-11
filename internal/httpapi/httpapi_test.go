package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
	"github.com/emanuel-sonnek/modbusly/internal/problem"
	"github.com/emanuel-sonnek/modbusly/internal/session"
	"github.com/emanuel-sonnek/modbusly/internal/values"
)

const (
	testToken  = "test-launch-token-0123456789abcdefghij"
	testHost   = "127.0.0.1:7502"
	testOrigin = "http://127.0.0.1:7502"
	// waitTimeout bounds waits for things that happen at once unless the
	// code under test is broken.
	waitTimeout = 5 * time.Second
)

// testEnv is the production handler with a deterministic Modbus server.
type testEnv struct {
	t        *testing.T
	handler  http.Handler
	sessions *access.Sessions
	manager  *session.Manager
	devices  *device.Store
	modbus   *modbustest.Server
}

func newEnv(t *testing.T, limits session.Limits) *testEnv {
	t.Helper()
	return newEnvOnPort(t, limits, 7502)
}

func newEnvOnPort(t *testing.T, limits session.Limits, port uint16) *testEnv {
	t.Helper()
	policy, err := access.NewPolicy(port, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(limits, nil)
	sessions, err := access.NewSessions(access.SessionsConfig{Token: testToken, OnStart: m.StartSession, OnEnd: m.EndSession})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "web interface") })
	devices := device.NewStore(t.TempDir())
	return &testEnv{
		t:        t,
		handler:  NewHandler(Config{Policy: policy, Sessions: sessions, Manager: m, Devices: devices, UI: ui, Version: "v-test"}),
		sessions: sessions,
		manager:  m,
		devices:  devices,
		modbus:   modbustest.NewServer(t, modbustest.Config{Size: 100, Identity: testIdentity}),
	}
}

// testIdentity is the device identification of the test server.
var testIdentity = &modbustest.Identity{
	Conformity: 0x82,
	Objects:    map[byte]string{0x00: "Modbusly", 0x01: "MBT", 0x02: "1.0", 0x04: "Test\tserver"},
}

// login starts a session through /session and returns its cookie.
func (e *testEnv) login() *http.Cookie {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/session?token="+testToken, nil)
	req.Host = testHost
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		e.t.Fatalf("login: status %d, want 303", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == access.CookieName {
			return c
		}
	}
	e.t.Fatal("login set no cookie")
	return nil
}

// request describes an API request; the zero value of each option means
// what the web interface sends.
type request struct {
	method, path string
	body         any // JSON-encoded unless it is a string
	cookie       *http.Cookie
	origin       string // default testOrigin for unsafe methods; "-" for none
	host         string // default testHost
	contentType  string // default application/json when there is a body
	ctx          context.Context
}

func (e *testEnv) do(r request) *httptest.ResponseRecorder {
	e.t.Helper()
	var body io.Reader
	switch b := r.body.(type) {
	case nil:
	case string:
		body = strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		body = bytes.NewReader(data)
	}
	req := httptest.NewRequest(r.method, r.path, body)
	if r.ctx != nil {
		req = req.WithContext(r.ctx)
	}
	req.Host = testHost
	if r.host != "" {
		req.Host = r.host
	}
	if r.body != nil {
		ct := "application/json"
		if r.contentType != "" {
			ct = r.contentType
		}
		req.Header.Set("Content-Type", ct)
	}
	switch {
	case r.origin == "-":
	case r.origin != "":
		req.Header.Set("Origin", r.origin)
	case r.method != http.MethodGet && r.method != http.MethodHead:
		req.Header.Set("Origin", testOrigin)
	}
	if r.cookie != nil {
		req.AddCookie(r.cookie)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

// decodeJSON decodes the body of rec into v and checks the status.
func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, status int, v any) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body)
	}
	if v == nil {
		return
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
}

// wantProblem checks that rec is a problem response with status and code,
// and returns it.
func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) problem.Details {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != problem.ContentType {
		t.Errorf("Content-Type = %q, want %q", ct, problem.ContentType)
	}
	var d problem.Details
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("decode problem %s: %v", rec.Body, err)
	}
	if d.Code != code || d.Status != status || d.Type != "about:blank" || d.Title != http.StatusText(status) {
		t.Errorf("problem = %+v, want status %d and code %q", d, status, code)
	}
	return d
}

// openSettings returns the body of POST /api/v1/connections for the test
// server.
func (e *testEnv) openSettings() map[string]any {
	host, port, _ := net.SplitHostPort(e.modbus.Addr())
	p, _ := strconv.Atoi(port)
	return map[string]any{"host": host, "port": p, "unitId": 1, "responseTimeoutMs": 2000}
}

// openConnection opens a connection to the test server for cookie's
// session and returns it.
func (e *testEnv) openConnection(cookie *http.Cookie) connectionDTO {
	e.t.Helper()
	var c connectionDTO
	decodeJSON(e.t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: e.openSettings(), cookie: cookie}), http.StatusCreated, &c)
	if c.State != "connected" {
		e.t.Fatalf("connection state = %q (%v), want connected", c.State, c.LastError)
	}
	return c
}

func (e *testEnv) enableWrites(cookie *http.Cookie, id string) {
	e.t.Helper()
	decodeJSON(e.t, e.do(request{method: http.MethodPatch, path: "/api/v1/connections/" + id, body: map[string]any{"writeMode": "enabled"}, cookie: cookie}), http.StatusOK, nil)
}

// apiEndpoints lists one request per API endpoint, for a connection id.
func apiEndpoints(id string) []request {
	c := "/api/v1/connections/" + id
	return []request{
		{method: http.MethodGet, path: "/api/v1/status"},
		{method: http.MethodDelete, path: "/api/v1/session"},
		{method: http.MethodGet, path: "/api/v1/connections"},
		{method: http.MethodPost, path: "/api/v1/connections", body: map[string]any{"host": "192.0.2.1", "unitId": 1}},
		{method: http.MethodGet, path: c},
		{method: http.MethodPatch, path: c, body: map[string]any{"writeMode": "enabled"}},
		{method: http.MethodDelete, path: c},
		{method: http.MethodPost, path: c + "/reconnect"},
		{method: http.MethodPost, path: c + "/read", body: map[string]any{"functionCode": 3, "address": 0, "quantity": 1}},
		{method: http.MethodPost, path: c + "/write", body: map[string]any{"requestId": "x", "functionCode": 6, "address": 0, "registers": []int{1}}},
		{method: http.MethodGet, path: c + "/journal"},
		{method: http.MethodPost, path: c + "/device-identification", body: map[string]any{"readDeviceIdCode": 1}},
		{method: http.MethodGet, path: c + "/history"},
		{method: http.MethodDelete, path: c + "/history"},
		{method: http.MethodGet, path: c + "/history/1"},
		{method: http.MethodGet, path: "/api/v1/recent-connections"},
		{method: http.MethodDelete, path: "/api/v1/recent-connections"},
		{method: http.MethodGet, path: "/api/v1/devices"},
		{method: http.MethodPost, path: "/api/v1/devices", body: map[string]any{"name": "P", "host": "192.0.2.1", "unitId": 1}},
		{method: http.MethodGet, path: "/api/v1/devices/" + id},
		{method: http.MethodPut, path: "/api/v1/devices/" + id, body: map[string]any{"name": "P", "host": "192.0.2.1", "unitId": 1}},
		{method: http.MethodDelete, path: "/api/v1/devices/" + id},
	}
}

func TestAPI_accessControl(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	conn := e.openConnection(cookie)
	e.enableWrites(cookie, conn.ID)
	before := e.modbus.Requests()

	for _, r := range apiEndpoints(conn.ID) {
		name := r.method + " " + strings.Replace(r.path, conn.ID, "{id}", 1)
		t.Run(name+" without a session gets 401", func(t *testing.T) {
			r := r
			wantProblem(t, e.do(r), http.StatusUnauthorized, "session_required")
		})
		t.Run(name+" for a foreign host name gets 421", func(t *testing.T) {
			r := r
			r.cookie, r.host = cookie, "attacker.example:7502"
			wantProblem(t, e.do(r), http.StatusMisdirectedRequest, "host_not_allowed")
		})
		t.Run(name+" from a foreign origin gets 403", func(t *testing.T) {
			r := r
			r.cookie, r.origin = cookie, "https://attacker.example"
			wantProblem(t, e.do(r), http.StatusForbidden, "origin_not_allowed")
		})
		if r.method != http.MethodGet {
			t.Run(name+" without Origin gets 403", func(t *testing.T) {
				r := r
				r.cookie, r.origin = cookie, "-"
				wantProblem(t, e.do(r), http.StatusForbidden, "origin_required")
			})
		}
	}

	if got := e.modbus.Requests(); got != before {
		t.Errorf("Modbus server received %d requests from refused API calls, want 0", got-before)
	}
	if all, err := e.devices.List(); err != nil || len(all) != 0 {
		t.Errorf("devices after refused API calls = %v, %v; want none", all, err)
	}
	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections/" + conn.ID, cookie: cookie}), http.StatusOK, &c)
	if c.State != "connected" {
		t.Errorf("connection state = %q after refused calls, want it untouched", c.State)
	}
}

func TestAPI_responseHeaders(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	tests := []struct {
		name string
		r    request
	}{
		{"a successful API response", request{method: http.MethodGet, path: "/api/v1/status", cookie: cookie}},
		{"an API problem response", request{method: http.MethodGet, path: "/api/v1/status"}},
		{"an unknown API path", request{method: http.MethodGet, path: "/api/v2/anything", cookie: cookie}},
		{"a cross-origin preflight", request{method: http.MethodOptions, path: "/api/v1/connections", origin: "https://attacker.example"}},
		{"a same-origin preflight", request{method: http.MethodOptions, path: "/api/v1/connections", cookie: cookie}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(tt.r)
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Error("security headers missing")
			}
			for name := range rec.Header() {
				if strings.HasPrefix(name, "Access-Control-") {
					t.Errorf("response carries CORS header %s", name)
				}
			}
		})
	}
}

func TestAPI_sessionExchangeAndWebInterface(t *testing.T) {
	e := newEnv(t, session.Limits{})

	t.Run("a wrong token gets 403 and no cookie", func(t *testing.T) {
		rec := e.do(request{method: http.MethodGet, path: "/session?token=wrong"})
		wantProblem(t, rec, http.StatusForbidden, "invalid_token")
		if rec.Header().Get("Set-Cookie") != "" {
			t.Error("a wrong token set a cookie")
		}
	})
	t.Run("the exchange checks the host name", func(t *testing.T) {
		rec := e.do(request{method: http.MethodGet, path: "/session?token=" + testToken, host: "attacker.example:7502"})
		wantProblem(t, rec, http.StatusMisdirectedRequest, "host_not_allowed")
		if rec.Header().Get("Set-Cookie") != "" {
			t.Error("a rebinding request received a cookie")
		}
	})
	t.Run("the exchange accepts only GET", func(t *testing.T) {
		rec := e.do(request{method: http.MethodPost, path: "/session?token=" + testToken})
		wantProblem(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	})
	t.Run("the web interface needs no session", func(t *testing.T) {
		rec := e.do(request{method: http.MethodGet, path: "/connections/abc"})
		if rec.Code != http.StatusOK || rec.Body.String() != "web interface" {
			t.Errorf("status %d, body %q; want the web interface", rec.Code, rec.Body)
		}
	})
	t.Run("the web interface checks the host name", func(t *testing.T) {
		wantProblem(t, e.do(request{method: http.MethodGet, path: "/", host: "attacker.example"}), http.StatusMisdirectedRequest, "host_not_allowed")
	})
}

func TestAPI_invalidRequests(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	id := e.openConnection(cookie).ID
	e.enableWrites(cookie, id)
	read := "/api/v1/connections/" + id + "/read"
	write := "/api/v1/connections/" + id + "/write"
	devid := "/api/v1/connections/" + id + "/device-identification"
	before := e.modbus.Requests()

	tests := []struct {
		name   string
		r      request
		status int
		code   string
		field  string
	}{
		{name: "form-encoded body", r: request{method: http.MethodPost, path: read, body: "functionCode=3", contentType: "application/x-www-form-urlencoded"}, status: 415, code: "unsupported_media_type"},
		{name: "text/plain body", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a"}`, contentType: "text/plain"}, status: 415, code: "unsupported_media_type"},
		{name: "JSON with charset is accepted", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":0,"quantity":1}`, contentType: "application/json; charset=utf-8"}, status: 200},
		{name: "body over 64 KiB", r: request{method: http.MethodPost, path: write, body: `{"requestId":"` + strings.Repeat("a", MaxBodyBytes) + `"}`}, status: 413, code: "body_too_large"},
		{name: "invalid JSON", r: request{method: http.MethodPost, path: read, body: `{"functionCode":`}, status: 400, code: "invalid_json"},
		{name: "empty body", r: request{method: http.MethodPost, path: read, body: ""}, status: 400, code: "invalid_json"},
		{name: "two JSON values", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":0,"quantity":1}{}`}, status: 400, code: "invalid_json"},
		{name: "JSON array", r: request{method: http.MethodPost, path: read, body: `[]`}, status: 400, code: "invalid_field"},
		{name: "unknown field", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":0,"quantity":1,"unitId":5}`}, status: 400, code: "unknown_field", field: "unitId"},
		{name: "string for a number", r: request{method: http.MethodPost, path: read, body: `{"functionCode":"3","address":0,"quantity":1}`}, status: 400, code: "invalid_field", field: "functionCode"},
		{name: "fractional address", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":1.5,"quantity":1}`}, status: 400, code: "invalid_field", field: "address"},
		{name: "missing function code", r: request{method: http.MethodPost, path: read, body: `{"address":0,"quantity":1}`}, status: 400, code: "missing_field", field: "functionCode"},
		{name: "missing quantity", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":0}`}, status: 400, code: "missing_field", field: "quantity"},
		{name: "address above 65535", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":65536,"quantity":1}`}, status: 400, code: "invalid_field", field: "address"},
		{name: "negative address", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":-1,"quantity":1}`}, status: 400, code: "invalid_field", field: "address"},
		{name: "read with a write function code", r: request{method: http.MethodPost, path: read, body: `{"functionCode":6,"address":0,"quantity":1}`}, status: 400, code: "invalid_field", field: "functionCode"},
		{name: "126 registers", r: request{method: http.MethodPost, path: read, body: `{"functionCode":3,"address":0,"quantity":126}`}, status: 400, code: "invalid_field", field: "quantity"},
		{name: "read beyond address 65535", r: request{method: http.MethodPost, path: read, body: `{"functionCode":1,"address":65535,"quantity":2}`}, status: 400, code: "invalid_field", field: "address"},
		{name: "write without requestId", r: request{method: http.MethodPost, path: write, body: `{"functionCode":6,"address":0,"registers":[1]}`}, status: 400, code: "missing_field", field: "requestId"},
		{name: "register value above 65535", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a","functionCode":6,"address":0,"registers":[65536]}`}, status: 400, code: "invalid_field", field: "registers"},
		{name: "negative register value", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a","functionCode":16,"address":0,"registers":[1,-1]}`}, status: 400, code: "invalid_field", field: "registers"},
		{name: "number as coil value", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a","functionCode":5,"address":0,"coils":[1]}`}, status: 400, code: "invalid_field", field: "coils"},
		{name: "coil write with registers", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a","functionCode":5,"address":0,"registers":[1]}`}, status: 400, code: "invalid_field", field: "registers"},
		{name: "two values for Write Single Coil", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a","functionCode":5,"address":0,"coils":[true,false]}`}, status: 400, code: "invalid_field", field: "coils"},
		{name: "unsupported write function code", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a","functionCode":22,"address":0,"registers":[1]}`}, status: 400, code: "invalid_field", field: "functionCode"},
		{name: "request identifier with a slash", r: request{method: http.MethodPost, path: write, body: `{"requestId":"a/b","functionCode":6,"address":0,"registers":[1]}`}, status: 400, code: "invalid_field", field: "requestId"},
		{name: "open without host", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"unitId":1}`}, status: 400, code: "missing_field", field: "host"},
		{name: "open without unit identifier", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"host":"192.0.2.1"}`}, status: 400, code: "missing_field", field: "unitId"},
		{name: "open with unit identifier 256", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"host":"192.0.2.1","unitId":256}`}, status: 400, code: "invalid_field", field: "unitId"},
		{name: "open with port 0", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"host":"192.0.2.1","unitId":1,"port":0}`}, status: 400, code: "invalid_field", field: "port"},
		{name: "open with a 50 ms timeout", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"host":"192.0.2.1","unitId":1,"responseTimeoutMs":50}`}, status: 400, code: "invalid_field", field: "responseTimeoutMs"},
		{name: "open with an invalid host", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"host":"not a host","unitId":1}`}, status: 400, code: "invalid_field", field: "host"},
		{name: "open with an unknown write mode", r: request{method: http.MethodPost, path: "/api/v1/connections", body: `{"host":"192.0.2.1","unitId":1,"writeMode":"yes"}`}, status: 400, code: "invalid_field", field: "writeMode"},
		{name: "patch without write mode", r: request{method: http.MethodPatch, path: "/api/v1/connections/" + id, body: `{}`}, status: 400, code: "missing_field", field: "writeMode"},
		{name: "patch with a string for trace", r: request{method: http.MethodPatch, path: "/api/v1/connections/" + id, body: `{"trace":"yes"}`}, status: 400, code: "invalid_field", field: "trace"},
		{name: "device identification without a code", r: request{method: http.MethodPost, path: devid, body: `{}`}, status: 400, code: "missing_field", field: "readDeviceIdCode"},
		{name: "device identification code 0", r: request{method: http.MethodPost, path: devid, body: `{"readDeviceIdCode":0}`}, status: 400, code: "invalid_field", field: "readDeviceIdCode"},
		{name: "device identification code 5", r: request{method: http.MethodPost, path: devid, body: `{"readDeviceIdCode":5}`}, status: 400, code: "invalid_field", field: "readDeviceIdCode"},
		{name: "stream access with an object", r: request{method: http.MethodPost, path: devid, body: `{"readDeviceIdCode":1,"objectId":0}`}, status: 400, code: "invalid_field", field: "objectId"},
		{name: "individual access without an object", r: request{method: http.MethodPost, path: devid, body: `{"readDeviceIdCode":4}`}, status: 400, code: "missing_field", field: "objectId"},
		{name: "object 256", r: request{method: http.MethodPost, path: devid, body: `{"readDeviceIdCode":4,"objectId":256}`}, status: 400, code: "invalid_field", field: "objectId"},
		{name: "device identification with an unknown field", r: request{method: http.MethodPost, path: devid, body: `{"readDeviceIdCode":1,"meiType":13}`}, status: 400, code: "unknown_field", field: "meiType"},
		{name: "history entry that is no number", r: request{method: http.MethodGet, path: "/api/v1/connections/" + id + "/history/abc"}, status: 404, code: "history_entry_not_found"},
		{name: "history entry that does not exist", r: request{method: http.MethodGet, path: "/api/v1/connections/" + id + "/history/999"}, status: 404, code: "history_entry_not_found"},
		{name: "history with POST", r: request{method: http.MethodPost, path: "/api/v1/connections/" + id + "/history", body: `{}`}, status: 405, code: "method_not_allowed"},
		{name: "patch of an unknown field", r: request{method: http.MethodPatch, path: "/api/v1/connections/" + id, body: `{"deviceName":"x"}`}, status: 400, code: "unknown_field", field: "deviceName"},
		{name: "the removed profiles endpoint", r: request{method: http.MethodGet, path: "/api/v1/profiles"}, status: 404, code: "not_found"},
		{name: "unknown connection", r: request{method: http.MethodGet, path: "/api/v1/connections/0123456789abcdef0123456789abcdef"}, status: 404, code: "connection_not_found"},
		{name: "wrong method", r: request{method: http.MethodPut, path: "/api/v1/connections/" + id, body: `{}`}, status: 405, code: "method_not_allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.r
			r.cookie = cookie
			rec := e.do(r)
			if tt.code == "" {
				if rec.Code != tt.status {
					t.Errorf("status = %d, want %d; body %s", rec.Code, tt.status, rec.Body)
				}
				return
			}
			d := wantProblem(t, rec, tt.status, tt.code)
			if d.Field != tt.field {
				t.Errorf("field = %q, want %q", d.Field, tt.field)
			}
		})
	}

	t.Run("405 names the allowed methods", func(t *testing.T) {
		rec := e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + id + "/journal", cookie: cookie})
		wantProblem(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
			t.Errorf("Allow = %q, want GET, HEAD", got)
		}
	})

	// Only the one valid read reached the server.
	if got := e.modbus.Requests() - before; got != 1 {
		t.Errorf("Modbus server received %d requests, want 1 (the valid read)", got)
	}
	if j, _ := e.manager.Journal(ownerOf(t, e, cookie), id); len(j) != 0 {
		t.Errorf("journal has %d entries, want 0: invalid writes are not attempts", len(j))
	}
}

// ownerOf returns the session ID of cookie, as the API sees it.
func ownerOf(t *testing.T, e *testEnv, cookie *http.Cookie) string {
	t.Helper()
	var id string
	h := e.sessions.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, _ := access.FromContext(r.Context())
		id = s.ID
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.AddCookie(cookie)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if id == "" {
		t.Fatal("cookie has no session")
	}
	return id
}

func TestAPI_connectionLifecycle(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()

	rec := e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: e.openSettings(), cookie: cookie})
	var c connectionDTO
	decodeJSON(t, rec, http.StatusCreated, &c)
	if rec.Header().Get("Location") != "/api/v1/connections/"+c.ID {
		t.Errorf("Location = %q, want the connection's path", rec.Header().Get("Location"))
	}
	if c.State != "connected" || c.WriteMode != "readOnly" || c.UnitID != 1 || c.ConnectTimeoutMs != 3000 || c.ResponseTimeoutMs != 2000 || c.LastError != nil || c.Responding {
		t.Errorf("new connection = %+v, want connected, read-only, unit 1, default connect timeout, not yet responding", c)
	}
	e.modbus.WaitOpenConnections(t, 1, waitTimeout)

	var list connectionListDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections", cookie: cookie}), http.StatusOK, &list)
	if len(list.Connections) != 1 || list.Connections[0].ID != c.ID {
		t.Errorf("list = %+v, want the new connection", list)
	}

	var patched connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPatch, path: "/api/v1/connections/" + c.ID, body: map[string]any{"writeMode": "enabled"}, cookie: cookie}), http.StatusOK, &patched)
	if patched.WriteMode != "enabled" {
		t.Errorf("writeMode after PATCH = %q, want enabled", patched.WriteMode)
	}

	var reconnected connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + c.ID + "/reconnect", cookie: cookie}), http.StatusOK, &reconnected)
	if reconnected.State != "connected" || reconnected.WriteMode != "enabled" {
		t.Errorf("after reconnect = %+v, want connected with writes still enabled", reconnected)
	}

	// A valid response marks the connection as responding.
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + c.ID + "/read", body: map[string]any{"functionCode": 1, "address": 0, "quantity": 1}, cookie: cookie}), http.StatusOK, nil)
	var got connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections/" + c.ID, cookie: cookie}), http.StatusOK, &got)
	if !got.Responding {
		t.Error("responding = false after a valid response")
	}

	rec = e.do(request{method: http.MethodDelete, path: "/api/v1/connections/" + c.ID, cookie: cookie})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE: status %d, body %q; want 204", rec.Code, rec.Body)
	}
	e.modbus.WaitOpenConnections(t, 0, waitTimeout)
	wantProblem(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections/" + c.ID, cookie: cookie}), http.StatusNotFound, "connection_not_found")
	wantProblem(t, e.do(request{method: http.MethodDelete, path: "/api/v1/connections/" + c.ID, cookie: cookie}), http.StatusNotFound, "connection_not_found")
}

func TestAPI_failedConnectionAttempt(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	p, _ := strconv.Atoi(port)

	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", cookie: cookie,
		body: map[string]any{"host": "127.0.0.1", "port": p, "unitId": 0, "writeMode": "enabled"}}), http.StatusCreated, &c)
	if c.State != "disconnected" || c.LastError == nil || c.UnitID != 0 {
		t.Fatalf("connection = %+v, want disconnected with lastError and unit 0", c)
	}

	t.Run("a write without connection is not sent", func(t *testing.T) {
		var w writeResultDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + c.ID + "/write", cookie: cookie,
			body: map[string]any{"requestId": "w1", "functionCode": 5, "address": 0, "coils": []bool{true}}}), http.StatusOK, &w)
		if w.Outcome != "notSent" || w.Error == nil || w.Error.Code != "not_connected" || w.Error.Sent || w.Transaction.Sent {
			t.Errorf("write = %+v, error %+v; want notSent / not_connected", w, w.Error)
		}
	})
	t.Run("a read without connection reports it", func(t *testing.T) {
		var r readResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + c.ID + "/read", cookie: cookie,
			body: map[string]any{"functionCode": 3, "address": 0, "quantity": 1}}), http.StatusOK, &r)
		if r.Error == nil || r.Error.Code != "not_connected" || r.Registers != nil {
			t.Errorf("read = %+v, want not_connected without values", r)
		}
	})
}

func TestAPI_sessionIsolation(t *testing.T) {
	e := newEnv(t, session.Limits{})
	alice, bob := e.login(), e.login()
	conn := e.openConnection(alice)
	e.enableWrites(alice, conn.ID)
	before := e.modbus.Requests()

	for _, r := range apiEndpoints(conn.ID) {
		// Devices belong to the machine, not to a session.
		if !strings.Contains(r.path, "/connections/"+conn.ID) {
			continue
		}
		t.Run(r.method+" "+strings.Replace(r.path, conn.ID, "{id}", 1)+" of another session gets 404", func(t *testing.T) {
			r := r
			r.cookie = bob
			wantProblem(t, e.do(r), http.StatusNotFound, "connection_not_found")
		})
	}

	var list connectionListDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections", cookie: bob}), http.StatusOK, &list)
	if len(list.Connections) != 0 {
		t.Errorf("other session lists %d connections, want 0", len(list.Connections))
	}
	if got := e.modbus.Requests(); got != before {
		t.Errorf("Modbus server received %d requests from the other session, want 0", got-before)
	}
	var c connectionDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections/" + conn.ID, cookie: alice}), http.StatusOK, &c)
	if c.State != "connected" || c.WriteMode != "enabled" {
		t.Errorf("owner's connection = %+v, want it untouched", c)
	}
}

func TestAPI_read(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	id := e.openConnection(cookie).ID
	path := "/api/v1/connections/" + id + "/read"

	t.Run("registers", func(t *testing.T) {
		var r readResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: map[string]any{"functionCode": 3, "address": 4, "quantity": 2}}), http.StatusOK, &r)
		want := []uint16{modbustest.HoldingRegisterAt(4), modbustest.HoldingRegisterAt(5)}
		if r.Error != nil || len(r.Registers) != 2 || r.Registers[0] != want[0] || r.Registers[1] != want[1] || r.Bits != nil {
			t.Fatalf("read = %+v, want registers %v", r, want)
		}
		tx := r.Transaction
		if !tx.Sent || tx.TransactionID == nil || tx.UnitID == nil || *tx.UnitID != 1 || tx.Request == nil || tx.Response == nil ||
			tx.SentAt == nil || tx.ReceivedAt == nil || tx.RoundTripMicros == nil || tx.ResponseFunction == nil || *tx.ResponseFunction != 3 {
			t.Errorf("transaction = %+v, want every field of a completed transaction", tx)
		}
		// MBAP: transaction ID, protocol 0, length 6, unit 1; PDU 03 0004 0002.
		if wantReq := "0000060103" + "00040002"; !strings.HasSuffix(*tx.Request, wantReq) {
			t.Errorf("request ADU = %s, want it to end with %s", *tx.Request, wantReq)
		}
		if r.Deviations == nil || len(r.Deviations) != 0 {
			t.Errorf("deviations = %v, want an empty list", r.Deviations)
		}
		high, low := values.DecodeText(want, values.HighByteFirst), values.DecodeText(want, values.LowByteFirst)
		if r.Text == nil || !slices.Equal(r.Text.HighByteFirst.Registers, high.Registers) || r.Text.HighByteFirst.Combined != high.Combined ||
			!slices.Equal(r.Text.LowByteFirst.Registers, low.Registers) || r.Text.LowByteFirst.Combined != low.Combined {
			t.Errorf("text = %+v, want both byte orders of %v", r.Text, want)
		}
	})

	t.Run("bits", func(t *testing.T) {
		var r readResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: map[string]any{"functionCode": 2, "address": 0, "quantity": 3}}), http.StatusOK, &r)
		for i, b := range r.Bits {
			if b != modbustest.DiscreteInputAt(i) {
				t.Errorf("bit %d = %v, want %v", i, b, modbustest.DiscreteInputAt(i))
			}
		}
		if len(r.Bits) != 3 || r.Registers != nil || r.Text != nil {
			t.Errorf("read = %+v, want three bits and no text", r)
		}
	})

	t.Run("an exception response is a 200 with the exception", func(t *testing.T) {
		var r readResponseDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: map[string]any{"functionCode": 4, "address": 99, "quantity": 5}}), http.StatusOK, &r)
		if r.Error == nil || r.Error.Code != "exception" || r.Error.ExceptionCode == nil || *r.Error.ExceptionCode != 2 ||
			r.Error.ExceptionName == nil || *r.Error.ExceptionName != "Illegal Data Address" || !r.Error.Sent {
			t.Fatalf("error = %+v, want exception 02 Illegal Data Address", r.Error)
		}
		if r.Registers != nil || r.Text != nil || r.Transaction.Response == nil || *r.Transaction.ResponseFunction != 0x84 {
			t.Errorf("read = %+v, want no values and the exception response", r)
		}
	})
}

func TestAPI_write(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	id := e.openConnection(cookie).ID
	path := "/api/v1/connections/" + id + "/write"
	body := map[string]any{"requestId": "user-action-1", "functionCode": 16, "address": 10, "registers": []int{0, 65535}}

	t.Run("a read-only connection refuses writes and sends nothing", func(t *testing.T) {
		// W4 at API level.
		before := e.modbus.Requests()
		wantProblem(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: body}), http.StatusConflict, "write_mode_read_only")
		if e.modbus.Requests() != before {
			t.Error("a write reached the server on a read-only connection")
		}
	})

	e.enableWrites(cookie, id)
	var first writeResultDTO

	t.Run("an enabled connection writes once and reports the outcome", func(t *testing.T) {
		before := e.modbus.Requests()
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: body}), http.StatusOK, &first)
		if first.Outcome != "confirmed" || first.Replayed || first.Error != nil || !first.Transaction.Sent || first.RequestID != "user-action-1" {
			t.Fatalf("write = %+v, want confirmed", first)
		}
		if e.modbus.HoldingRegister(10) != 0 || e.modbus.HoldingRegister(11) != 0xFFFF {
			t.Error("the server does not hold the written values")
		}
		if got := e.modbus.Requests() - before; got != 1 {
			t.Errorf("server received %d requests, want 1", got)
		}
	})

	t.Run("a repeated requestId returns the recorded outcome and sends nothing", func(t *testing.T) {
		// W5 at API level.
		before := e.modbus.Requests()
		var again writeResultDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: body}), http.StatusOK, &again)
		if !again.Replayed || again.Outcome != first.Outcome || again.At != first.At || *again.Transaction.TransactionID != *first.Transaction.TransactionID {
			t.Errorf("repeat = %+v, want the recorded result of %+v", again, first)
		}
		if e.modbus.Requests() != before {
			t.Error("the repeated write was sent")
		}
	})

	t.Run("a requestId reused for a different write is refused", func(t *testing.T) {
		before := e.modbus.Requests()
		other := map[string]any{"requestId": "user-action-1", "functionCode": 16, "address": 10, "registers": []int{1, 2}}
		wantProblem(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie, body: other}), http.StatusConflict, "request_id_reused")
		if e.modbus.Requests() != before {
			t.Error("the conflicting write was sent")
		}
	})

	t.Run("a rejected write is a 200 with outcome rejected", func(t *testing.T) {
		var w writeResultDTO
		decodeJSON(t, e.do(request{method: http.MethodPost, path: path, cookie: cookie,
			body: map[string]any{"requestId": "user-action-2", "functionCode": 5, "address": 100, "coils": []bool{true}}}), http.StatusOK, &w)
		if w.Outcome != "rejected" || w.Error == nil || w.Error.Code != "exception" || *w.Error.ExceptionCode != 2 {
			t.Errorf("write = %+v, want rejected with exception 02", w)
		}
	})

	t.Run("the journal lists every attempt in order", func(t *testing.T) {
		var j journalDTO
		decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections/" + id + "/journal", cookie: cookie}), http.StatusOK, &j)
		if len(j.Entries) != 2 || j.Entries[0].RequestID != "user-action-1" || j.Entries[1].Outcome != "rejected" {
			t.Fatalf("journal = %+v, want the confirmed and the rejected write", j)
		}
		if len(j.Entries[0].Registers) != 2 || j.Entries[0].Registers[1] != 0xFFFF || j.Entries[0].Replayed {
			t.Errorf("journal entry = %+v, want the written values", j.Entries[0])
		}
	})
}

func TestAPI_cancelledRequestSendsNothing(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()
	id := e.openConnection(cookie).ID
	e.enableWrites(cookie, id)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the browser has gone away before the write was sent
	before := e.modbus.Requests()

	var w writeResultDTO
	decodeJSON(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections/" + id + "/write", cookie: cookie, ctx: ctx,
		body: map[string]any{"requestId": "gone", "functionCode": 6, "address": 1, "registers": []int{5}}}), http.StatusOK, &w)

	if w.Outcome != "notSent" || w.Error == nil || w.Error.Code != "cancelled" {
		t.Errorf("write = %+v, error %+v; want notSent / cancelled", w, w.Error)
	}
	if e.modbus.Requests() != before {
		t.Error("the cancelled write was sent")
	}
}

func TestAPI_connectionLimit(t *testing.T) {
	e := newEnv(t, session.Limits{MaxConnections: 1})
	cookie := e.login()
	e.openConnection(cookie)

	wantProblem(t, e.do(request{method: http.MethodPost, path: "/api/v1/connections", body: e.openSettings(), cookie: cookie}), http.StatusConflict, "connection_limit")
	e.openConnection(e.login()) // another session has its own limit
}

func TestAPI_endingTheSessionClosesItsConnections(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie, other := e.login(), e.login()
	e.openConnection(cookie)
	e.openConnection(cookie)
	e.openConnection(other)
	e.modbus.WaitOpenConnections(t, 3, waitTimeout)

	rec := e.do(request{method: http.MethodDelete, path: "/api/v1/session", cookie: cookie})

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("Set-Cookie = %q, want the cookie removed", rec.Header().Get("Set-Cookie"))
	}
	e.modbus.WaitOpenConnections(t, 1, waitTimeout)
	wantProblem(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections", cookie: cookie}), http.StatusUnauthorized, "session_required")
	var list connectionListDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/connections", cookie: other}), http.StatusOK, &list)
	if len(list.Connections) != 1 {
		t.Errorf("other session has %d connections, want 1", len(list.Connections))
	}
}

func TestAPI_status(t *testing.T) {
	e := newEnv(t, session.Limits{})
	cookie := e.login()

	var s statusDTO
	decodeJSON(t, e.do(request{method: http.MethodGet, path: "/api/v1/status", cookie: cookie}), http.StatusOK, &s)

	if s.Version != "v-test" || s.Exposed || s.Limits.MaxConnections != session.DefaultLimits.MaxConnections ||
		s.Limits.JournalSize != session.DefaultLimits.JournalSize || s.Limits.MaxBodyBytes != MaxBodyBytes ||
		s.Limits.RecentConnections != session.RecentSize || s.Limits.MaxDevices != device.MaxDevices || s.Limits.MaxReads != device.MaxReads ||
		s.Session.IdleTimeoutSeconds != int(access.DefaultIdleTimeout/time.Second) {
		t.Errorf("status = %+v", s)
	}
	expires, err := time.Parse(time.RFC3339, s.Session.ExpiresAt)
	if err != nil || time.Until(expires) < access.DefaultIdleTimeout-time.Minute {
		t.Errorf("expiresAt = %q (%v), want about 12 hours from now", s.Session.ExpiresAt, err)
	}
}

// TestAPI_overHTTP drives the API through a real HTTP server with a cookie
// jar, as the browser does.
func TestAPI_overHTTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	e := newEnvOnPort(t, session.Limits{}, uint16(port))
	srv := httptest.NewUnstartedServer(e.handler)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar, Timeout: waitTimeout}
	base := srv.URL
	origin := "http://127.0.0.1:" + strconv.Itoa(port)

	send := func(method, path string, body any) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			data, _ := json.Marshal(body)
			r = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet {
			req.Header.Set("Origin", origin)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}

	if resp := send(http.MethodGet, "/api/v1/connections", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("before login: status %d, want 401", resp.StatusCode)
	}
	resp := send(http.MethodGet, "/session?token="+testToken, nil)
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/" {
		t.Fatalf("login: status %d at %s, want the web interface after the redirect", resp.StatusCode, resp.Request.URL)
	}
	host, mbPort, _ := net.SplitHostPort(e.modbus.Addr())
	p, _ := strconv.Atoi(mbPort)
	resp = send(http.MethodPost, "/api/v1/connections", map[string]any{"host": host, "port": p, "unitId": 255, "writeMode": "enabled"})
	var conn connectionDTO
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&conn) != nil {
		t.Fatalf("open: status %d", resp.StatusCode)
	}
	resp = send(http.MethodPost, "/api/v1/connections/"+conn.ID+"/write", map[string]any{"requestId": "http-1", "functionCode": 5, "address": 2, "coils": []bool{true}})
	var w writeResultDTO
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&w) != nil || w.Outcome != "confirmed" {
		t.Fatalf("write: status %d, outcome %q", resp.StatusCode, w.Outcome)
	}
	if !e.modbus.Coil(2) {
		t.Error("coil 2 was not written")
	}
}
