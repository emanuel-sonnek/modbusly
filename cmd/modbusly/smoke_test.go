//go:build smoke

package main

// Runtime smoke test of a built binary, the production artefact rather than
// the code under go test: CI builds it with CGO_ENABLED=0 and -tags embedui
// and runs this test on a Linux, a Windows and a macOS runner
// (docs/testing.md#continuous-integration). Run it locally with
//
//	MODBUSLY_SMOKE_BIN="$PWD/bin/modbusly" go test -tags smoke -run '^TestSmoke' ./cmd/modbusly
//
// The release workflow runs it against the binary of each release archive
// on a runner of its platform and sets MODBUSLY_SMOKE_VERSION to the
// version it stamped. Without MODBUSLY_SMOKE_BIN the test fails instead of
// being skipped, so a CI job that lost its binary cannot pass.

import (
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

const (
	smokeBinaryEnv = "MODBUSLY_SMOKE_BIN"
	// Optional: the version the binary must report.
	smokeVersionEnv = "MODBUSLY_SMOKE_VERSION"
)

func smokeBinary(t *testing.T) string {
	t.Helper()
	bin := os.Getenv(smokeBinaryEnv)
	if bin == "" {
		t.Fatalf("%s is not set; point it at a binary built with scripts/build.sh", smokeBinaryEnv)
	}
	// go test runs in the package directory, so a relative path would not
	// name what the caller meant.
	if !filepath.IsAbs(bin) {
		t.Fatalf("%s = %q, want an absolute path", smokeBinaryEnv, bin)
	}
	return bin
}

func TestSmoke_buildSettings(t *testing.T) {
	info, err := buildinfo.ReadFile(smokeBinary(t))
	if err != nil {
		t.Fatalf("read build information: %v", err)
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	want := map[string]string{
		"CGO_ENABLED": "0",
		"-trimpath":   "true",
		"GOOS":        runtime.GOOS,
		"GOARCH":      runtime.GOARCH,
	}
	for k, v := range want {
		if settings[k] != v {
			t.Errorf("build setting %s = %q, want %q", k, settings[k], v)
		}
	}
	if tags := strings.Split(settings["-tags"], ","); !slices.Contains(tags, "embedui") {
		t.Errorf("build tags %q, want embedui", settings["-tags"])
	}
	// The binary is built from the standard library alone: no test or build
	// dependency can have been linked in.
	if len(info.Deps) != 0 {
		for _, d := range info.Deps {
			t.Errorf("module dependency %s %s linked into the binary", d.Path, d.Version)
		}
	}
}

func TestSmoke_version(t *testing.T) {
	out, err := exec.Command(smokeBinary(t), "version").CombinedOutput()
	if err != nil {
		t.Fatalf("modbusly version: %v; output: %s", err, out)
	}
	if !regexp.MustCompile(`(?m)^modbusly \S+\nweb interface: embedded\n$`).Match(out) {
		t.Errorf("modbusly version printed %q, want the version and an embedded web interface", out)
	}
	// The release workflow names the version it stamped.
	if want := os.Getenv(smokeVersionEnv); want != "" && !strings.HasPrefix(string(out), "modbusly "+want+"\n") {
		t.Errorf("modbusly version printed %q, want version %s", out, want)
	}
}

func TestSmoke_servesAndReads(t *testing.T) {
	token := access.NewToken()
	s := startBinary(t, smokeBinary(t), token)

	if resp := s.call(t, http.MethodGet, "/api/v1/status", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("API before login: status %d, want 401", resp.StatusCode)
	}
	s.login(t, s.base()+"/session?token="+token)

	t.Run("web interface", func(t *testing.T) {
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
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("X-Content-Type-Options %q, want nosniff", got)
		}
		// Content types are fixed in internal/webui, not taken from the
		// operating system's MIME tables, which differ between systems.
		script := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindSubmatch(page)
		if script == nil {
			t.Fatalf("no script under /assets/ in %.300s", page)
		}
		asset := s.call(t, http.MethodGet, string(script[1]), "")
		mediaType, _, _ := mime.ParseMediaType(asset.Header.Get("Content-Type"))
		if asset.StatusCode != http.StatusOK || mediaType != "text/javascript" {
			t.Errorf("%s: status %d, type %q; want 200 text/javascript", script[1], asset.StatusCode, asset.Header.Get("Content-Type"))
		}
	})

	t.Run("Modbus read through the API", func(t *testing.T) {
		device := modbustest.NewServer(t, modbustest.Config{Size: 16})
		host, portText, err := net.SplitHostPort(device.Addr())
		if err != nil {
			t.Fatal(err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			t.Fatal(err)
		}

		resp := s.call(t, http.MethodPost, "/api/v1/connections", fmt.Sprintf(`{"host":%q,"port":%d,"unitId":1}`, host, port))
		var conn struct{ ID, State string }
		decodeSmoke(t, resp, http.StatusCreated, &conn)
		if conn.State != "connected" {
			t.Fatalf("connection state %q, want connected", conn.State)
		}

		resp = s.call(t, http.MethodPost, "/api/v1/connections/"+conn.ID+"/read", `{"functionCode":3,"address":2,"quantity":4}`)
		var read struct {
			Registers []uint16
			Error     json.RawMessage
		}
		decodeSmoke(t, resp, http.StatusOK, &read)
		want := []uint16{modbustest.HoldingRegisterAt(2), modbustest.HoldingRegisterAt(3), modbustest.HoldingRegisterAt(4), modbustest.HoldingRegisterAt(5)}
		if !slices.Equal(read.Registers, want) || string(read.Error) != "null" {
			t.Errorf("read registers %v, error %s; want %v and no error", read.Registers, read.Error, want)
		}
		if n := device.Requests(); n != 1 {
			t.Errorf("the device received %d requests, want 1", n)
		}

		if resp := s.call(t, http.MethodDelete, "/api/v1/connections/"+conn.ID, ""); resp.StatusCode != http.StatusNoContent {
			t.Errorf("close connection: status %d, want 204", resp.StatusCode)
		}
	})

	code, err := s.stopProcess()
	switch {
	case err != nil:
		t.Error(err)
	case runtime.GOOS == "windows":
		// Go cannot send os.Interrupt to another process on Windows, so the
		// process is killed; graceful shutdown is covered by the in-process
		// tests only.
	case code != exitOK:
		t.Errorf("exit code after interrupt = %d, want %d; output:\n%s", code, exitOK, s.output)
	}
}

// smokeServer is the binary started by startBinary, with the helpers of the
// in-process tests.
type smokeServer struct {
	*server
	stopProcess func() (int, error)
}

// startBinary starts bin on a free loopback port with token as launch token
// and an empty configuration directory, and waits for its launch URL. The
// process is stopped when the test ends.
func startBinary(t *testing.T, bin, token string) *smokeServer {
	t.Helper()
	out := newBannerWriter()
	cmd := exec.Command(bin, "--listen", "127.0.0.1:0", "--no-browser", "--config-dir", t.TempDir())
	cmd.Env = append(os.Environ(), tokenEnv+"="+token)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", bin, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	stopped := false
	var code int
	var stopErr error
	stop := func() (int, error) {
		if stopped {
			return code, stopErr
		}
		stopped = true
		if runtime.GOOS == "windows" {
			stopErr = cmd.Process.Kill()
		} else {
			stopErr = cmd.Process.Signal(os.Interrupt)
		}
		select {
		case err := <-done:
			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				stopErr = errors.Join(stopErr, err)
			}
			code = cmd.ProcessState.ExitCode()
		case <-time.After(shutdownTimeout + 5*time.Second):
			_ = cmd.Process.Kill()
			stopErr = errors.Join(stopErr, errors.New("modbusly did not stop in time"))
		}
		return code, stopErr
	}
	t.Cleanup(func() { _, _ = stop() })

	var url string
	select {
	case url = <-out.url:
	case err := <-done:
		t.Fatalf("modbusly exited before serving (%v); output:\n%s", err, out)
	case <-time.After(10 * time.Second):
		t.Fatalf("no launch URL printed; output:\n%s", out)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &smokeServer{
		server:      &server{launchURL: url, output: out, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}},
		stopProcess: stop,
	}
}

func decodeSmoke(t *testing.T, resp *http.Response, status int, v any) {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d; body %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, status, body)
	}
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("%s %s: %v; body %s", resp.Request.Method, resp.Request.URL.Path, err, body)
	}
}
