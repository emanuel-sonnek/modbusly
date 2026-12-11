//go:build podman

package main

// Smoke test of the production container image (docs/podman.md): talks to a
// running Modbusly container over HTTP, as a browser on the Podman host
// does, and has it reach the PyModbus test server over the container
// network, through the Podman host (host.containers.internal) and through the
// host's LAN address. scripts/podman-smoke.sh builds the image, starts the
// containers and runs this test with
//
//	go test -tags podman -count=1 -run '^TestPodman' ./cmd/modbusly
//
// Required environment: MODBUSLY_PODMAN_URL (the published address, for
// example http://127.0.0.1:17702), MODBUSLY_PODMAN_TOKEN (the container's
// launch token) and MODBUSLY_PODMAN_MODBUS (host:port of the PyModbus test
// server as the container sees it). Without them the test fails instead of
// being skipped. Optional: MODBUSLY_PODMAN_VERSION, the version the image
// was built with; MODBUSLY_PODMAN_HOST_MODBUS and MODBUSLY_PODMAN_LAN_MODBUS,
// host:port of a PyModbus test server published on the Podman host's
// address that host.containers.internal resolves to and on its LAN address.
// Without them those scenarios are skipped.

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
)

// podmanEnv returns the environment variable name, failing the test if it
// is not set.
func podmanEnv(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s is not set; run scripts/podman-smoke.sh", name)
	}
	return v
}

// podmanServer returns a client of the container under test, logged in
// with its launch token.
func podmanServer(t *testing.T) *server {
	t.Helper()
	base := strings.TrimSuffix(podmanEnv(t, "MODBUSLY_PODMAN_URL"), "/")
	token := podmanEnv(t, "MODBUSLY_PODMAN_TOKEN")
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{
		launchURL: base + "/session?token=" + token,
		output:    newBannerWriter(),
		client:    &http.Client{Jar: jar, Timeout: 10 * time.Second},
		stop:      func() int { return exitOK },
	}
	s.login(t, s.launchURL)
	return s
}

func decodePodman(t *testing.T, resp *http.Response, status int, v any) {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d; body %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, status, body)
	}
	if v != nil {
		if err := json.Unmarshal(body, v); err != nil {
			t.Fatalf("%s %s: %v; body %s", resp.Request.Method, resp.Request.URL.Path, err, body)
		}
	}
}

// splitHostPort splits the host:port in the environment variable name.
func splitHostPort(t *testing.T, name string) (string, int) {
	t.Helper()
	host, portText, err := net.SplitHostPort(podmanEnv(t, name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return host, port
}

// pymodbusRegisters returns the holding registers of the PyModbus reference
// device (unit 1) from address on: the fixture of
// internal/interop/pymodbus/server.py.
func pymodbusRegisters(address, quantity int) []uint16 {
	var out []uint16
	for a := address; a < address+quantity; a++ {
		out = append(out, uint16((a*7919+0x1234)%0x10000))
	}
	return out
}

// podmanConnection opens a connection through the container and returns
// its ID.
func podmanConnection(t *testing.T, s *server, host string, port, unit int) string {
	t.Helper()
	resp := s.call(t, http.MethodPost, "/api/v1/connections", fmt.Sprintf(`{"host":%q,"port":%d,"unitId":%d}`, host, port, unit))
	var conn struct{ ID, State string }
	decodePodman(t, resp, http.StatusCreated, &conn)
	if conn.State != "connected" {
		t.Fatalf("connection to %s:%d: state %q, want connected", host, port, conn.State)
	}
	return conn.ID
}

// podmanReadRegisters reads holding registers through the connection.
func podmanReadRegisters(t *testing.T, s *server, id string, address, quantity int) []uint16 {
	t.Helper()
	resp := s.call(t, http.MethodPost, "/api/v1/connections/"+id+"/read", fmt.Sprintf(`{"functionCode":3,"address":%d,"quantity":%d}`, address, quantity))
	var read struct {
		Registers []uint16
		Error     json.RawMessage
	}
	decodePodman(t, resp, http.StatusOK, &read)
	if string(read.Error) != "null" {
		t.Fatalf("read: error %s", read.Error)
	}
	return read.Registers
}

func TestPodman_webInterface(t *testing.T) {
	s := podmanServer(t)

	resp := s.call(t, http.MethodGet, "/", "")
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), `<div id="root">`) {
		t.Fatalf("status %d, body %.200s; want the built web interface", resp.StatusCode, page)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("Content-Security-Policy %q, want default-src 'self'", csp)
	}

	// Every file the page loads is served from the image with its type.
	wantTypes := map[string]string{".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml"}
	refs := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllSubmatch(page, -1)
	if len(refs) < 2 {
		t.Fatalf("index.html references %d files, want the script and the stylesheet at least", len(refs))
	}
	for _, ref := range refs {
		path := string(ref[1])
		asset := s.call(t, http.MethodGet, path, "")
		mediaType, _, _ := mime.ParseMediaType(asset.Header.Get("Content-Type"))
		want, typed := wantTypes[path[strings.LastIndex(path, "."):]]
		if asset.StatusCode != http.StatusOK || typed && mediaType != want {
			t.Errorf("%s: status %d, type %q; want 200 %s", path, asset.StatusCode, mediaType, want)
		}
	}

	// The Host check works behind Podman's port publishing as without it.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.base()+"/", nil)
	req.Host = "attacker.example"
	foreign, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	foreign.Body.Close()
	if foreign.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("foreign host: status %d, want 421", foreign.StatusCode)
	}
}

func TestPodman_session(t *testing.T) {
	anonymous := &server{launchURL: podmanEnv(t, "MODBUSLY_PODMAN_URL") + "/session?token=x", client: &http.Client{Timeout: 10 * time.Second}}
	if resp := anonymous.call(t, http.MethodGet, "/api/v1/status", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("API without a session: status %d, want 401", resp.StatusCode)
	}
	if resp := anonymous.call(t, http.MethodGet, "/session?token="+access.NewToken(), ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a wrong launch token: status %d, want 403", resp.StatusCode)
	}

	s := podmanServer(t)
	st := s.status(t)
	if st["exposed"] != true {
		t.Errorf("status = %v, want exposed true: the container listens on 0.0.0.0", st)
	}
	if want := os.Getenv("MODBUSLY_PODMAN_VERSION"); want != "" && st["version"] != want {
		t.Errorf("status version %v, want %q", st["version"], want)
	}
}

// TestPodman_containerNetwork reaches the PyModbus test server by its name
// on an internal Podman network. It leaves its connections open, so that
// the script's shutdown check stops a server with open connections.
func TestPodman_containerNetwork(t *testing.T) {
	s := podmanServer(t)
	host, port := splitHostPort(t, "MODBUSLY_PODMAN_MODBUS")

	t.Run("reads the reference device", func(t *testing.T) {
		id := podmanConnection(t, s, host, port, 1)
		if got, want := podmanReadRegisters(t, s, id, 100, 3), pymodbusRegisters(100, 3); !slices.Equal(got, want) {
			t.Errorf("registers %v, want %v", got, want)
		}
	})

	t.Run("writes only after write mode is enabled", func(t *testing.T) {
		id := podmanConnection(t, s, host, port, 3) // the writable device
		write := `{"requestId":"podman-smoke-1","functionCode":6,"address":10,"registers":[4242]}`
		resp := s.call(t, http.MethodPost, "/api/v1/connections/"+id+"/write", write)
		var refused struct{ Code string }
		decodePodman(t, resp, http.StatusConflict, &refused)
		if refused.Code != "write_mode_read_only" {
			t.Errorf("write in read-only mode: code %q, want write_mode_read_only", refused.Code)
		}

		decodePodman(t, s.call(t, http.MethodPatch, "/api/v1/connections/"+id, `{"writeMode":"enabled"}`), http.StatusOK, nil)
		var outcome struct{ Outcome string }
		decodePodman(t, s.call(t, http.MethodPost, "/api/v1/connections/"+id+"/write", write), http.StatusOK, &outcome)
		if outcome.Outcome != "confirmed" {
			t.Errorf("write outcome %q, want confirmed", outcome.Outcome)
		}
		if got := podmanReadRegisters(t, s, id, 10, 1); !slices.Equal(got, []uint16{4242}) {
			t.Errorf("register after the write %v, want [4242]", got)
		}
	})

	t.Run("saves a device in the data volume", func(t *testing.T) {
		resp := s.call(t, http.MethodPost, "/api/v1/devices", fmt.Sprintf(`{"name":"Podman smoke","host":%q,"port":%d,"unitId":1}`, host, port))
		decodePodman(t, resp, http.StatusCreated, nil)
	})
}

// podmanRemoteRead reads the PyModbus reference device at the host:port in
// the environment variable name through the container, then closes the
// connection.
func podmanRemoteRead(t *testing.T, name string) {
	t.Helper()
	if os.Getenv(name) == "" {
		t.Skip(name + " is not set")
	}
	s := podmanServer(t)
	host, port := splitHostPort(t, name)

	id := podmanConnection(t, s, host, port, 1)
	if got, want := podmanReadRegisters(t, s, id, 2, 2), pymodbusRegisters(2, 2); !slices.Equal(got, want) {
		t.Errorf("registers %v, want %v", got, want)
	}
	decodePodman(t, s.call(t, http.MethodDelete, "/api/v1/connections/"+id, ""), http.StatusNoContent, nil)
}

func TestPodman_host(t *testing.T) {
	podmanRemoteRead(t, "MODBUSLY_PODMAN_HOST_MODBUS")
}

func TestPodman_lan(t *testing.T) {
	podmanRemoteRead(t, "MODBUSLY_PODMAN_LAN_MODBUS")
}
