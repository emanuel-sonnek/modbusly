package access

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/problem"
)

// okHandler answers 200 and records that it was reached.
func okHandler(reached *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*reached = true
		w.WriteHeader(http.StatusOK)
	})
}

// problemCode decodes the code of a problem response.
func problemCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != problem.ContentType {
		t.Fatalf("Content-Type = %q, want %q", ct, problem.ContentType)
	}
	var d problem.Details
	if err := json.NewDecoder(rec.Body).Decode(&d); err != nil {
		t.Fatalf("decode problem: %v", err)
	}
	return d.Code
}

func TestNewPolicy_rejectsInvalidAllowedHosts(t *testing.T) {
	for _, entry := range []string{"", "bad host", "example.com:0", "example.com:65536", "example.com:http", "-leading.example", "exa_mple.com", "[::1]:x", "a..b"} {
		t.Run(entry, func(t *testing.T) {
			if _, err := NewPolicy(7502, []string{entry}, nil); err == nil {
				t.Errorf("NewPolicy accepted %q", entry)
			}
		})
	}
	if _, err := NewPolicy(0, nil, nil); err == nil {
		t.Error("NewPolicy accepted port 0")
	}
}

func TestPolicy_CheckHost(t *testing.T) {
	p, err := NewPolicy(7502, []string{"modbusly.example", "LAB-PC.local:8443", "192.168.1.10", "fe80::1", "[2001:db8::1]:9000"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	accepted := []string{
		"127.0.0.1:7502", "localhost:7502", "LOCALHOST:7502", "[::1]:7502",
		"modbusly.example:7502", "modbusly.example", "MODBUSLY.EXAMPLE",
		"lab-pc.local:8443",
		"192.168.1.10:7502", "192.168.1.10",
		"[fe80::1]:7502",
		"[2001:db8::1]:9000",
	}
	rejected := []string{
		"", "attacker.example:7502", "127.0.0.1:7503", "127.0.0.1", "localhost", "127.0.0.2:7502",
		"modbusly.example:7503", "lab-pc.local:7502", "lab-pc.local", "[2001:db8::1]:7502",
		"modbusly.example.attacker.example:7502", "0.0.0.0:7502",
	}
	for _, host := range accepted {
		t.Run("accepts "+host, func(t *testing.T) {
			var reached bool
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = host
			rec := httptest.NewRecorder()
			p.CheckHost(okHandler(&reached)).ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !reached {
				t.Errorf("status = %d, reached = %v; want 200", rec.Code, reached)
			}
		})
	}
	for _, host := range rejected {
		t.Run("rejects "+host, func(t *testing.T) {
			var reached bool
			req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
			req.Host = host
			rec := httptest.NewRecorder()
			p.CheckHost(okHandler(&reached)).ServeHTTP(rec, req)
			if rec.Code != http.StatusMisdirectedRequest || reached {
				t.Fatalf("status = %d, reached = %v; want 421 before the handler", rec.Code, reached)
			}
			if code := problemCode(t, rec); code != "host_not_allowed" {
				t.Errorf("code = %q, want host_not_allowed", code)
			}
		})
	}
}

func TestPolicy_CheckOrigin(t *testing.T) {
	p, err := NewPolicy(7502, []string{"modbusly.example"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		method   string
		headers  map[string][]string
		wantCode string // empty: accepted
	}{
		{name: "same-origin GET without Origin", method: http.MethodGet},
		{name: "GET with Sec-Fetch-Site same-origin", method: http.MethodGet, headers: map[string][]string{"Sec-Fetch-Site": {"same-origin"}}},
		{name: "POST from the UI origin", method: http.MethodPost, headers: map[string][]string{"Origin": {"http://127.0.0.1:7502"}, "Sec-Fetch-Site": {"same-origin"}}},
		{name: "DELETE from localhost", method: http.MethodDelete, headers: map[string][]string{"Origin": {"http://localhost:7502"}}},
		{name: "PATCH from an allowed name over a TLS proxy", method: http.MethodPatch, headers: map[string][]string{"Origin": {"https://modbusly.example"}}},
		{name: "POST without Origin", method: http.MethodPost, wantCode: "origin_required"},
		{name: "PUT without Origin", method: http.MethodPut, wantCode: "origin_required"},
		{name: "DELETE without Origin", method: http.MethodDelete, wantCode: "origin_required"},
		{name: "OPTIONS preflight without Origin", method: http.MethodOptions, wantCode: "origin_required"},
		{name: "POST from another site", method: http.MethodPost, headers: map[string][]string{"Origin": {"https://attacker.example"}}, wantCode: "origin_not_allowed"},
		{name: "POST from another local port", method: http.MethodPost, headers: map[string][]string{"Origin": {"http://127.0.0.1:8080"}}, wantCode: "origin_not_allowed"},
		{name: "POST from a sandboxed frame", method: http.MethodPost, headers: map[string][]string{"Origin": {"null"}}, wantCode: "origin_not_allowed"},
		{name: "GET from another site", method: http.MethodGet, headers: map[string][]string{"Origin": {"https://attacker.example"}}, wantCode: "origin_not_allowed"},
		{name: "cross-origin preflight", method: http.MethodOptions, headers: map[string][]string{"Origin": {"https://attacker.example"}, "Access-Control-Request-Method": {"POST"}}, wantCode: "origin_not_allowed"},
		{name: "two Origin headers", method: http.MethodPost, headers: map[string][]string{"Origin": {"http://127.0.0.1:7502", "https://attacker.example"}}, wantCode: "origin_not_allowed"},
		{name: "GET with Sec-Fetch-Site cross-site", method: http.MethodGet, headers: map[string][]string{"Sec-Fetch-Site": {"cross-site"}}, wantCode: "cross_site_request"},
		{name: "GET with Sec-Fetch-Site same-site", method: http.MethodGet, headers: map[string][]string{"Sec-Fetch-Site": {"same-site"}}, wantCode: "cross_site_request"},
		{name: "GET typed into the address bar", method: http.MethodGet, headers: map[string][]string{"Sec-Fetch-Site": {"none"}}, wantCode: "cross_site_request"},
		{name: "allowed Origin but cross-site fetch metadata", method: http.MethodPost, headers: map[string][]string{"Origin": {"http://127.0.0.1:7502"}, "Sec-Fetch-Site": {"cross-site"}}, wantCode: "cross_site_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reached bool
			req := httptest.NewRequest(tt.method, "/api/v1/connections", strings.NewReader("{}"))
			for k, vs := range tt.headers {
				for _, v := range vs {
					req.Header.Add(k, v)
				}
			}
			rec := httptest.NewRecorder()
			p.CheckOrigin(okHandler(&reached)).ServeHTTP(rec, req)

			if tt.wantCode == "" {
				if rec.Code != http.StatusOK || !reached {
					t.Errorf("status = %d, reached = %v; want 200", rec.Code, reached)
				}
				return
			}
			if rec.Code != http.StatusForbidden || reached {
				t.Fatalf("status = %d, reached = %v; want 403 before the handler", rec.Code, reached)
			}
			if code := problemCode(t, rec); code != tt.wantCode {
				t.Errorf("code = %q, want %q", code, tt.wantCode)
			}
			for name := range rec.Header() {
				if strings.HasPrefix(name, "Access-Control-") {
					t.Errorf("response carries CORS header %s", name)
				}
			}
		})
	}
}

func TestNoStore(t *testing.T) {
	var reached bool
	rec := httptest.NewRecorder()
	NoStore(okHandler(&reached)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestPolicy_logsRefusals(t *testing.T) {
	var log bytes.Buffer
	p, err := NewPolicy(7502, nil, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var reached bool
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "attacker.example"
	p.CheckHost(okHandler(&reached)).ServeHTTP(httptest.NewRecorder(), req)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/connections", nil)
	req.Header.Set("Origin", "https://attacker.example")
	p.CheckOrigin(okHandler(&reached)).ServeHTTP(httptest.NewRecorder(), req)

	for _, want := range []string{"host=attacker.example", "code=origin_not_allowed", "origin=[https://attacker.example]"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log %q lacks %q", log.String(), want)
		}
	}
}
