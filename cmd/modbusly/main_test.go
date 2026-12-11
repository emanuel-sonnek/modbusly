package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

func runForTest(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return runWithEnv(t, map[string]string{}, args...)
}

func runWithEnv(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(t.Context(), args, func(k string) string { return env[k] }, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRun_version(t *testing.T) {
	saved := version
	version = "v1.2.3-test"
	t.Cleanup(func() { version = saved })

	code, stdout, stderr := runForTest(t, "version")

	if code != exitOK {
		t.Fatalf("exit code = %d, want %d; stderr: %s", code, exitOK, stderr)
	}
	if !strings.HasPrefix(stdout, "modbusly v1.2.3-test\n") {
		t.Errorf("stdout = %q, want it to start with the stamped version", stdout)
	}
	if !strings.Contains(stdout, "web interface: ") {
		t.Errorf("stdout = %q, want the web interface state", stdout)
	}
}

func TestRun_help(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"version", "--help"}, {"healthcheck", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runForTest(t, args...)

			if code != exitOK {
				t.Errorf("exit code = %d, want %d", code, exitOK)
			}
			for _, want := range []string{"Usage:", "--listen", "--config-dir", "healthcheck", listenEnv, allowedHostsEnv, configDirEnv} {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout = %q, want usage that names %s", stdout, want)
				}
			}
			if stderr != "" {
				t.Errorf("stderr = %q, want empty", stderr)
			}
		})
	}
}

func TestRun_usageErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "unknown flag", args: []string{"--frobnicate"}, wantErr: "flag provided but not defined: -frobnicate"},
		{name: "unknown flag after version", args: []string{"version", "--frobnicate"}, wantErr: "flag provided but not defined: -frobnicate"},
		{name: "flag without value", args: []string{"--listen"}, wantErr: "flag needs an argument: -listen"},
		{name: "unexpected argument", args: []string{"serve"}, wantErr: `unexpected argument "serve"`},
		{name: "unexpected argument after version", args: []string{"version", "extra"}, wantErr: `unexpected argument "extra"`},
		{name: "non-loopback listen address", args: []string{"--listen", "0.0.0.0:7502"}, wantErr: "needs --allow-remote"},
		{name: "host name with --allow-remote", args: []string{"--listen", "example.com:7502", "--allow-remote"}, wantErr: "use an IP address"},
		{name: "short token", args: []string{"--token", "too-short"}, wantErr: "at least 32 characters"},
		{name: "invalid allowed host", args: []string{"--allowed-host", "bad host"}, wantErr: `allowed host "bad host"`},
		{name: "allowed host with port 0", args: []string{"--allowed-host", "example.com:0"}, wantErr: "port must be a number"},
		{name: "empty configuration directory", args: []string{"--config-dir", ""}, wantErr: "--config-dir must name a directory"},
		{name: "unexpected argument after healthcheck", args: []string{"healthcheck", "extra"}, wantErr: `unexpected argument "extra"`},
		{name: "health check without a port", args: []string{"healthcheck", "--listen", "127.0.0.1"}, wantErr: "invalid listen address"},
		{name: "health check of port 0", args: []string{"healthcheck", "--listen", "127.0.0.1:0"}, wantErr: "needs a port from 1 to 65535"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runForTest(t, tt.args...)

			if code != exitUsage {
				t.Errorf("exit code = %d, want %d", code, exitUsage)
			}
			if !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.wantErr)
			}
			if !strings.Contains(stderr, "Usage:") {
				t.Errorf("stderr = %q, want usage", stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
		})
	}
}

func TestRun_addressInUse(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { occupied.Close() })
	addr := occupied.Addr().String()

	code, _, stderr := runForTest(t, "--listen", addr)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr, "cannot listen on "+addr) {
		t.Errorf("stderr = %q, want it to name the address", stderr)
	}
}

func TestCheckListenAddr(t *testing.T) {
	accepted := []string{"127.0.0.1:7502", "127.0.0.2:7502", "[::1]:7502", "localhost:7502", "127.0.0.1:0", "127.0.0.1:65535"}
	for _, addr := range accepted {
		t.Run("accepts "+addr, func(t *testing.T) {
			if err := checkListenAddr(addr, false); err != nil {
				t.Errorf("checkListenAddr(%q) = %v, want nil", addr, err)
			}
		})
	}

	rejected := []string{
		":7502",               // all interfaces
		"0.0.0.0:7502",        // all IPv4 interfaces
		"[::]:7502",           // all IPv6 interfaces
		"192.168.1.10:7502",   // private network address
		"example.com:7502",    // name that may resolve anywhere
		"127.0.0.1",           // no port
		"127.0.0.1:65536",     // port out of range
		"127.0.0.1:-1",        // negative port
		"127.0.0.1:http",      // service name
		"127.0.0.1:07502",     // leading zero
		"[::ffff:10.0.0.1]:1", // IPv4-mapped private address
	}
	for _, addr := range rejected {
		t.Run("rejects "+addr, func(t *testing.T) {
			if err := checkListenAddr(addr, false); err == nil {
				t.Errorf("checkListenAddr(%q) = nil, want an error", addr)
			}
		})
	}

	acceptedRemote := []string{":7502", "0.0.0.0:7502", "[::]:7502", "192.168.1.10:7502", "[2001:db8::1]:7502", "127.0.0.1:7502"}
	for _, addr := range acceptedRemote {
		t.Run("with --allow-remote accepts "+addr, func(t *testing.T) {
			if err := checkListenAddr(addr, true); err != nil {
				t.Errorf("checkListenAddr(%q, true) = %v, want nil", addr, err)
			}
		})
	}
	rejectedRemote := []string{"example.com:7502", "192.168.1.10", "192.168.1.10:http", "0.0.0.0:65536"}
	for _, addr := range rejectedRemote {
		t.Run("with --allow-remote rejects "+addr, func(t *testing.T) {
			if err := checkListenAddr(addr, true); err == nil {
				t.Errorf("checkListenAddr(%q, true) = nil, want an error", addr)
			}
		})
	}
}

func TestCheckBoundAddr(t *testing.T) {
	tests := []struct {
		name        string
		addr        net.Addr
		allowRemote bool
		wantErr     bool
	}{
		{name: "IPv4 loopback is accepted", addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7502}},
		{name: "IPv6 loopback is accepted", addr: &net.TCPAddr{IP: net.IPv6loopback, Port: 7502}},
		{name: "localhost resolved to a private address is rejected", addr: &net.TCPAddr{IP: net.IPv4(192, 168, 1, 10), Port: 7502}, wantErr: true},
		{name: "unspecified address is rejected", addr: &net.TCPAddr{IP: net.IPv4zero, Port: 7502}, wantErr: true},
		{name: "unspecified address is accepted with --allow-remote", addr: &net.TCPAddr{IP: net.IPv4zero, Port: 7502}, allowRemote: true},
		{name: "non-TCP address is rejected", addr: &net.UnixAddr{Name: "/tmp/sock", Net: "unix"}, allowRemote: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := checkBoundAddr(tt.addr, tt.allowRemote)
			if (err != nil) != tt.wantErr {
				t.Errorf("checkBoundAddr(%v) = %v, want error: %v", tt.addr, err, tt.wantErr)
			}
		})
	}
}

// bannerWriter collects the output of run and reports the launch URL once
// the banner has been printed. It is safe for concurrent use.
type bannerWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	url  chan string
	sent bool
}

var launchURL = regexp.MustCompile(`http://\S+/session\?token=\S+`)

func newBannerWriter() *bannerWriter { return &bannerWriter{url: make(chan string, 1)} }

func (w *bannerWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	if m := launchURL.FindString(w.buf.String()); m != "" && !w.sent {
		w.sent = true
		w.url <- m
	}
	return n, err
}

func (w *bannerWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// server is a running modbusly started by startServer.
type server struct {
	launchURL string
	output    *bannerWriter
	client    *http.Client
	stop      func() int // cancels the context and returns the exit code
}

// startServer runs modbusly with args and env until the test ends and
// waits for its launch URL.
func startServer(t *testing.T, env map[string]string, args ...string) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out := newBannerWriter()
	done := make(chan int, 1)
	go func() { done <- run(ctx, args, func(k string) string { return env[k] }, io.Discard, out) }()
	stopped := false
	var code int
	stop := func() int {
		if !stopped {
			stopped = true
			cancel()
			select {
			case code = <-done:
			case <-time.After(shutdownTimeout + 5*time.Second):
				t.Fatal("modbusly did not stop after cancellation")
			}
		}
		return code
	}
	t.Cleanup(func() { stop() })

	var url string
	select {
	case url = <-out.url:
	case code := <-done:
		t.Fatalf("modbusly exited with %d before serving; output:\n%s", code, out)
	case <-time.After(5 * time.Second):
		t.Fatalf("no launch URL printed; output:\n%s", out)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &server{launchURL: url, output: out, client: &http.Client{Jar: jar, Timeout: 5 * time.Second}, stop: stop}
}

// base returns scheme and host of the launch URL.
func (s *server) base() string {
	u, _ := url.Parse(s.launchURL)
	return u.Scheme + "://" + u.Host
}

// call sends a request to the server as the web interface does.
func (s *server) call(t *testing.T, method, path string, body string) *http.Response {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, s.base()+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", s.base())
	}
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// login opens url in the client and checks that it lands on the web
// interface with a session.
func (s *server) login(t *testing.T, url string) {
	t.Helper()
	resp := s.call(t, http.MethodGet, strings.TrimPrefix(url, s.base()), "")
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/" {
		t.Fatalf("login: status %d at %s, want the web interface", resp.StatusCode, resp.Request.URL)
	}
}

// status returns GET /api/v1/status.
func (s *server) status(t *testing.T) map[string]any {
	t.Helper()
	resp := s.call(t, http.MethodGet, "/api/v1/status", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d", resp.StatusCode)
	}
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRun_localModeWithGeneratedToken(t *testing.T) {
	s := startServer(t, nil, "--listen", "127.0.0.1:0")

	token := strings.TrimPrefix(launchURL.FindString(s.launchURL), s.base()+"/session?token=")
	if len(token) != 43 {
		t.Errorf("printed token %q, want 43 characters (256 bits)", token)
	}
	if resp := s.call(t, http.MethodGet, "/api/v1/status", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("API before login: status %d, want 401", resp.StatusCode)
	}
	s.login(t, s.launchURL)
	if st := s.status(t); st["exposed"] != false {
		t.Errorf("status = %v, want exposed false", st)
	}
	if strings.Contains(s.output.String(), "serving on the network") {
		t.Error("local mode warns about network exposure")
	}

	resp, err := s.client.Get(s.base() + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), `<html lang="en">`) {
		t.Errorf("status %d, body %.200s; want the web interface", resp.StatusCode, page)
	}
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Error("the web interface lacks the security headers")
	}
	if resp := s.call(t, http.MethodPost, "/", "{}"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /: status %d, want 405", resp.StatusCode)
	}
	if resp := s.call(t, http.MethodGet, "/api/v1/unknown", ""); resp.StatusCode != http.StatusNotFound || resp.Header.Get("Content-Type") != "application/problem+json" {
		t.Errorf("unknown API path: status %d, type %q; want a 404 problem, never the web interface", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if code := s.stop(); code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if _, err := s.client.Get(s.base() + "/"); err == nil {
		t.Error("server still accepts requests after shutdown")
	}
}

func TestRun_tokenFromEnvironment(t *testing.T) {
	const token = "environment-token-0123456789abcdefghij"
	s := startServer(t, map[string]string{tokenEnv: token}, "--listen", "127.0.0.1:0")

	if strings.Contains(s.output.String(), token) {
		t.Error("the output repeats the token set by the user")
	}
	if !strings.Contains(s.output.String(), "token=<your token>") {
		t.Errorf("banner %q, want a placeholder for the token", s.output)
	}
	resp := s.call(t, http.MethodGet, "/session?token="+access.NewToken(), "")
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a random token: status %d, want 403", resp.StatusCode)
	}
	s.login(t, s.base()+"/session?token="+token)
	s.status(t)
}

func TestRun_tokenFlagOverridesEnvironment(t *testing.T) {
	const flagToken = "flag-token-0123456789abcdefghijklmnop"
	s := startServer(t, map[string]string{tokenEnv: "environment-token-0123456789abcdefghij"}, "--listen", "127.0.0.1:0", "--token", flagToken)
	s.login(t, s.base()+"/session?token="+flagToken)
}

func TestRun_shortTokenFromEnvironmentIsRefused(t *testing.T) {
	code, _, stderr := runWithEnv(t, map[string]string{tokenEnv: "short"}, "--listen", "127.0.0.1:0")
	if code != exitUsage || !strings.Contains(stderr, "at least 32 characters") {
		t.Errorf("exit code %d, stderr %q; want a usage error about the token length", code, stderr)
	}
}

func TestRun_exposedMode(t *testing.T) {
	s := startServer(t, nil, "--listen", "0.0.0.0:0", "--allow-remote", "--allowed-host", "modbusly.example")

	if !strings.Contains(s.output.String(), "serving on the network") {
		t.Errorf("output lacks the exposure warning:\n%s", s.output)
	}
	if !strings.HasPrefix(s.launchURL, "http://127.0.0.1:") {
		t.Errorf("launch URL %q, want a loopback address for the local browser", s.launchURL)
	}
	s.login(t, s.launchURL)
	if st := s.status(t); st["exposed"] != true {
		t.Errorf("status = %v, want exposed true", st)
	}

	// A host name that was not allowed is refused even with a session.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.base()+"/api/v1/status", nil)
	req.Host = "attacker.example"
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("foreign host: status %d, want 421", resp.StatusCode)
	}
	req.Host = "modbusly.example"
	resp, err = s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("allowed host without its cookie: status %d, want 401 (past the Host check)", resp.StatusCode)
	}
}

func TestRun_shutdownClosesModbusConnections(t *testing.T) {
	mb := modbustest.NewServer(t, modbustest.Config{Size: 10})
	s := startServer(t, nil, "--listen", "127.0.0.1:0")
	s.login(t, s.launchURL)
	host, port, _ := net.SplitHostPort(mb.Addr())
	resp := s.call(t, http.MethodPost, "/api/v1/connections", `{"host":"`+host+`","port":`+port+`,"unitId":1}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("open: status %d", resp.StatusCode)
	}
	mb.WaitOpenConnections(t, 1, 5*time.Second)

	if code := s.stop(); code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	mb.WaitOpenConnections(t, 0, 5*time.Second)
}

func TestRun_devicesPersistAcrossRestarts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	s := startServer(t, nil, "--listen", "127.0.0.1:0", "--config-dir", dir)
	s.login(t, s.launchURL)
	if !strings.Contains(s.output.String(), filepath.Join(dir, "devices.json")) {
		t.Errorf("startup output does not name the device file:\n%s", s.output)
	}
	resp := s.call(t, http.MethodPost, "/api/v1/devices", `{"name":"Meter","host":"192.0.2.10","unitId":1}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create device: status %d", resp.StatusCode)
	}
	if code := s.stop(); code != exitOK {
		t.Fatalf("exit code = %d", code)
	}

	again := startServer(t, nil, "--listen", "127.0.0.1:0", "--config-dir", dir)
	again.login(t, again.launchURL)
	resp = again.call(t, http.MethodGet, "/api/v1/devices", "")
	var list struct {
		Devices []struct {
			Name string `json:"name"`
		} `json:"devices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if len(list.Devices) != 1 || list.Devices[0].Name != "Meter" {
		t.Errorf("devices after a restart = %+v, want the saved one", list.Devices)
	}
}

func TestRun_environmentUsageErrors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr []string
	}{
		{
			name:    "non-loopback listen address without --allow-remote",
			env:     map[string]string{listenEnv: "0.0.0.0:7502"},
			wantErr: []string{listenEnv + ":", "needs --allow-remote"},
		},
		{
			name:    "invalid listen address",
			env:     map[string]string{listenEnv: "7502"},
			wantErr: []string{listenEnv + ":", "invalid --listen address"},
		},
		{
			name:    "invalid allowed host",
			env:     map[string]string{allowedHostsEnv: "ok.example, bad host"},
			wantErr: []string{allowedHostsEnv + ":", `allowed host "bad host"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, stderr := runWithEnv(t, tt.env)

			if code != exitUsage {
				t.Errorf("exit code = %d, want %d", code, exitUsage)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr, want)
				}
			}
		})
	}
}

func TestRun_listenFromEnvironment(t *testing.T) {
	s := startServer(t, map[string]string{listenEnv: "127.0.0.1:0"})

	if !strings.HasPrefix(s.launchURL, "http://127.0.0.1:") {
		t.Errorf("launch URL %q, want the loopback address from %s", s.launchURL, listenEnv)
	}
	s.login(t, s.launchURL)
}

func TestRun_listenFlagOverridesEnvironment(t *testing.T) {
	// The environment alone would be refused: it names a non-loopback
	// address without --allow-remote.
	s := startServer(t, map[string]string{listenEnv: "0.0.0.0:7502"}, "--listen", "127.0.0.1:0")

	s.login(t, s.launchURL)
	if st := s.status(t); st["exposed"] != false {
		t.Errorf("status = %v, want exposed false", st)
	}
}

func TestRun_allowedHostsFromEnvironment(t *testing.T) {
	s := startServer(t, map[string]string{allowedHostsEnv: " one.example, modbusly.example:8080 ,"},
		"--listen", "127.0.0.1:0", "--allowed-host", "flag.example")

	for host, want := range map[string]int{
		"one.example":           http.StatusUnauthorized,
		"modbusly.example:8080": http.StatusUnauthorized,
		"flag.example":          http.StatusUnauthorized,
		"modbusly.example:9090": http.StatusMisdirectedRequest,
		"attacker.example":      http.StatusMisdirectedRequest,
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.base()+"/api/v1/status", nil)
		req.Host = host
		resp, err := s.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("Host %s: status %d, want %d", host, resp.StatusCode, want)
		}
	}
}

func TestRun_configDirFromEnvironment(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "from-env")
	s := startServer(t, map[string]string{configDirEnv: dir}, "--listen", "127.0.0.1:0")

	if !strings.Contains(s.output.String(), filepath.Join(dir, "devices.json")) {
		t.Errorf("startup output does not name the device file in %s:\n%s", configDirEnv, s.output)
	}
	flagDir := filepath.Join(t.TempDir(), "from-flag")
	again := startServer(t, map[string]string{configDirEnv: dir}, "--listen", "127.0.0.1:0", "--config-dir", flagDir)
	if !strings.Contains(again.output.String(), filepath.Join(flagDir, "devices.json")) {
		t.Errorf("--config-dir does not override %s:\n%s", configDirEnv, again.output)
	}
}

func TestRun_healthcheck(t *testing.T) {
	s := startServer(t, nil, "--listen", "127.0.0.1:0")
	addr := strings.TrimPrefix(s.base(), "http://")
	_, port, _ := net.SplitHostPort(addr)

	t.Run("succeeds for the address given with --listen", func(t *testing.T) {
		code, stdout, stderr := runForTest(t, "healthcheck", "--listen", addr)
		if code != exitOK || !strings.Contains(stdout, "serving on http://"+addr+"/") {
			t.Errorf("exit code %d, stdout %q, stderr %q; want success naming %s", code, stdout, stderr, addr)
		}
	})
	t.Run("uses the listen address from the environment", func(t *testing.T) {
		code, _, stderr := runWithEnv(t, map[string]string{listenEnv: addr}, "healthcheck")
		if code != exitOK {
			t.Errorf("exit code %d, stderr %q; want success", code, stderr)
		}
	})
	t.Run("checks the loopback address for an unspecified host", func(t *testing.T) {
		code, stdout, stderr := runForTest(t, "healthcheck", "--listen", "0.0.0.0:"+port)
		if code != exitOK || !strings.Contains(stdout, "http://127.0.0.1:"+port+"/") {
			t.Errorf("exit code %d, stdout %q, stderr %q; want success on 127.0.0.1", code, stdout, stderr)
		}
	})
	t.Run("fails once the server has stopped", func(t *testing.T) {
		s.stop()
		code, _, stderr := runForTest(t, "healthcheck", "--listen", addr)
		if code != exitError || !strings.Contains(stderr, "health check failed") {
			t.Errorf("exit code %d, stderr %q; want a failed health check", code, stderr)
		}
	})
}

func TestRun_healthcheckFailsForOtherAnswers(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(other.Close)

	code, _, stderr := runForTest(t, "healthcheck", "--listen", strings.TrimPrefix(other.URL, "http://"))

	if code != exitError || !strings.Contains(stderr, "302 Found") {
		t.Errorf("exit code %d, stderr %q; want a failure naming the redirect, which is not followed", code, stderr)
	}
}

func TestRun_healthcheckTimesOut(t *testing.T) {
	// Accepts connections and reads requests, but never answers; a
	// connection ends when the client gives up and closes it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(io.Discard, c)
				c.Close()
			}()
		}
	}()

	start := time.Now()
	code, _, stderr := runForTest(t, "healthcheck", "--listen", ln.Addr().String())

	if code != exitError || !strings.Contains(stderr, "health check failed") {
		t.Errorf("exit code %d, stderr %q; want a failed health check", code, stderr)
	}
	if elapsed := time.Since(start); elapsed > healthTimeout+2*time.Second {
		t.Errorf("health check took %v, want it bounded by %v", elapsed, healthTimeout)
	}
}

func TestHealthTarget(t *testing.T) {
	tests := map[string]string{
		"0.0.0.0:7502":   "127.0.0.1:7502",
		":7502":          "127.0.0.1:7502",
		"[::]:7502":      "[::1]:7502",
		"127.0.0.1:7502": "127.0.0.1:7502",
		"localhost:7502": "localhost:7502",
		"10.0.0.5:8080":  "10.0.0.5:8080",
	}
	for addr, want := range tests {
		t.Run(addr, func(t *testing.T) {
			got, err := healthTarget(addr)
			if err != nil || got != want {
				t.Errorf("healthTarget(%q) = %q, %v; want %q", addr, got, err, want)
			}
		})
	}
	for _, addr := range []string{"7502", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:x", "127.0.0.1:07502"} {
		t.Run("rejects "+addr, func(t *testing.T) {
			if got, err := healthTarget(addr); err == nil {
				t.Errorf("healthTarget(%q) = %q, want an error", addr, got)
			}
		})
	}
}
