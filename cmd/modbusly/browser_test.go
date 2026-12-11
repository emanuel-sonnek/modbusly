package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// launches records the files the tests asked to open; no test starts a
// real browser.
var launches struct {
	sync.Mutex
	paths    []string
	contents []string
	err      error
}

func init() {
	launcher = func(path string) error {
		launches.Lock()
		defer launches.Unlock()
		if launches.err != nil {
			return launches.err
		}
		b, _ := os.ReadFile(path)
		launches.paths = append(launches.paths, path)
		launches.contents = append(launches.contents, string(b))
		return nil
	}
}

// recordLaunches resets the record and returns a function that reports the
// opened files and their contents at the time of opening.
func recordLaunches(t *testing.T, err error) func() ([]string, []string) {
	t.Helper()
	launches.Lock()
	launches.paths, launches.contents, launches.err = nil, nil, err
	launches.Unlock()
	t.Cleanup(func() {
		launches.Lock()
		launches.err = nil
		launches.Unlock()
	})
	return func() ([]string, []string) {
		launches.Lock()
		defer launches.Unlock()
		return append([]string(nil), launches.paths...), append([]string(nil), launches.contents...)
	}
}

// desktop is an environment with a graphical session on Linux.
var desktop = map[string]string{"DISPLAY": ":0"}

func TestRun_opensBrowserWithStartFile(t *testing.T) {
	opened := recordLaunches(t, nil)
	s := startServer(t, desktop, "--listen", "127.0.0.1:0")
	s.waitOutput(t, "Your browser should open Modbusly now")

	paths, contents := opened()
	if len(paths) != 1 {
		t.Fatalf("opened %v, want one start file", paths)
	}
	if !strings.Contains(contents[0], `content="0;url=`+s.launchURL+`"`) {
		t.Errorf("start file %q does not forward to %s", contents[0], s.launchURL)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(paths[0])
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("start file mode %o, want 600: it holds the launch token", mode)
		}
	}
	if code := s.stop(); code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if _, err := os.Stat(paths[0]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("start file still there after stopping: %v", err)
	}
}

func TestRun_doesNotOpenBrowser(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		args []string
	}{
		{"flag", desktop, []string{"--listen", "127.0.0.1:0", "--no-browser"}},
		{"environment", map[string]string{"DISPLAY": ":0", noBrowserEnv: "1"}, []string{"--listen", "127.0.0.1:0"}},
		{"allow remote", desktop, []string{"--listen", "127.0.0.1:0", "--allow-remote"}},
		{"exposed", desktop, []string{"--listen", ":0", "--allow-remote"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opened := recordLaunches(t, nil)
			s := startServer(t, tt.env, tt.args...)
			s.stop()
			if paths, _ := opened(); len(paths) != 0 {
				t.Errorf("opened %v, want no browser", paths)
			}
			if strings.Contains(s.output.String(), "Your browser should open") {
				t.Errorf("output %q says that the browser opens", s.output)
			}
		})
	}
}

func TestRun_noBrowserFlagOverridesEnvironment(t *testing.T) {
	opened := recordLaunches(t, nil)
	s := startServer(t, map[string]string{"DISPLAY": ":0", noBrowserEnv: "1"}, "--listen", "127.0.0.1:0", "--no-browser=false")
	s.waitOutput(t, "Your browser should open Modbusly now")
	s.stop()
	if paths, _ := opened(); len(paths) != 1 {
		t.Errorf("opened %v, want the start file", paths)
	}
}

func TestRun_browserFailureKeepsServing(t *testing.T) {
	recordLaunches(t, errors.New("no opener"))
	s := startServer(t, desktop, "--listen", "127.0.0.1:0")
	s.waitOutput(t, "the browser was not opened")
	s.login(t, s.launchURL)
	if matches, _ := filepath.Glob(filepath.Join(os.TempDir(), launchFilePattern)); len(matches) != 0 {
		// Other processes may leave such files; only ours would hold this token.
		for _, m := range matches {
			if b, _ := os.ReadFile(m); strings.Contains(string(b), s.launchURL) {
				t.Errorf("start file %s left behind after a failed launch", m)
			}
		}
	}
}

func TestRun_noGraphicalSession(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("Windows and macOS always have a graphical session")
	}
	opened := recordLaunches(t, nil)
	s := startServer(t, nil, "--listen", "127.0.0.1:0")
	s.waitOutput(t, "no graphical session")
	s.stop()
	if paths, _ := opened(); len(paths) != 0 {
		t.Errorf("opened %v without a graphical session", paths)
	}
}

// waitOutput waits until the output of s contains want.
func (s *server) waitOutput(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.output.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("output %q does not contain %q", s.output, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// useDefaultListen makes addr the default address for the test.
func useDefaultListen(t *testing.T, addr string) {
	t.Helper()
	old := defaultListen
	defaultListen = addr
	t.Cleanup(func() { defaultListen = old })
}

// freePorts returns a loopback address whose port and the next one are
// free at the time of the call.
func freePorts(t *testing.T) string {
	t.Helper()
	for range 20 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().(*net.TCPAddr)
		l.Close()
		if addr.Port >= 65535 {
			continue
		}
		next, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(addr.Port+1)))
		if err != nil {
			continue
		}
		next.Close()
		return addr.String()
	}
	t.Fatal("no two adjacent free ports")
	return ""
}

func TestRun_defaultPortInUseByAnotherProgram(t *testing.T) {
	addr := freePorts(t)
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("port taken meanwhile: %v", err)
	}
	other.Listener = l
	other.Start()
	t.Cleanup(other.Close)
	useDefaultListen(t, addr)

	s := startServer(t, nil)
	_, port, _ := net.SplitHostPort(addr)
	if strings.Contains(s.launchURL, ":"+port+"/") {
		t.Errorf("launch URL %s uses the occupied port", s.launchURL)
	}
	if !strings.Contains(s.output.String(), "using the next free port") {
		t.Errorf("output %q does not say that another port is used", s.output)
	}
	s.login(t, s.launchURL)
}

func TestRun_alreadyRunning(t *testing.T) {
	first := startServer(t, nil, "--listen", "127.0.0.1:0")
	addr := strings.TrimPrefix(first.base(), "http://")
	useDefaultListen(t, addr)

	code, _, stderr := runForTest(t)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr, addr+" is in use by a program that answers like Modbusly") {
		t.Errorf("stderr = %q, want it to say that Modbusly is probably already running", stderr)
	}
	// The answer can come from another user's program, so the message must
	// not send the user to that address.
	if strings.Contains(stderr, "http://"+addr) {
		t.Errorf("stderr = %q points the user to the occupied address", stderr)
	}
}

func TestRun_defaultPortAndFallbackPortsInUse(t *testing.T) {
	// Occupy the default port and every fallback port after it.
	var addr string
	for range 20 {
		first, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		held := []net.Listener{first}
		for p := port + 1; p <= port+fallbackPorts; p++ {
			l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
			if err != nil {
				break
			}
			held = append(held, l)
		}
		if len(held) == fallbackPorts+1 {
			t.Cleanup(func() {
				for _, l := range held {
					l.Close()
				}
			})
			addr = first.Addr().String()
			break
		}
		for _, l := range held {
			l.Close()
		}
	}
	if addr == "" {
		t.Skip("no run of free ports")
	}
	useDefaultListen(t, addr)

	code, _, stderr := runForTest(t)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if want := fmt.Sprintf("cannot listen on %s or the %d ports after it", addr, fallbackPorts); !strings.Contains(stderr, want) {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestRun_listenFromEnvironmentInUseHasNoFallback(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { occupied.Close() })
	addr := occupied.Addr().String()

	code, _, stderr := runWithEnv(t, map[string]string{listenEnv: addr})

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr, "cannot listen on "+addr+":") {
		t.Errorf("stderr = %q, want it to name the address without trying others", stderr)
	}
}

func TestAddrInUse(t *testing.T) {
	inUse := &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
	if !addrInUse(inUse) {
		t.Errorf("%v is not taken for an address in use", inUse)
	}
	denied := &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EACCES)}
	if addrInUse(denied) {
		t.Errorf("%v is taken for an address in use", denied)
	}
	if addrInUse(errors.New("other")) {
		t.Error("a plain error is taken for an address in use")
	}
}

func TestNoBrowserFromEnv(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, " FALSE ": false, "1": true, "true": true, "yes": true} {
		if got := noBrowserFromEnv(func(string) string { return v }); got != want {
			t.Errorf("%s=%q: %v, want %v", noBrowserEnv, v, got, want)
		}
	}
}

func TestLaunchPage_escapesTheURL(t *testing.T) {
	page := launchPage(`http://127.0.0.1:7502/session?token=a"b<c&d`)
	if strings.Contains(page, `a"b`) || strings.Contains(page, "<c") {
		t.Errorf("page %q does not escape the URL", page)
	}
	if !strings.Contains(page, "a&#34;b&lt;c&amp;d") {
		t.Errorf("page %q lacks the escaped URL", page)
	}
}

func TestSandboxedBrowser(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".local/share/flatpak/exports/share/applications")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "org.example.Browser.desktop"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	if !sandboxedBrowser("org.example.Browser.desktop", env) {
		t.Error("a Flatpak browser is not recognised")
	}
	for _, id := range []string{"", "missing.desktop", "../org.example.Browser.desktop"} {
		if sandboxedBrowser(id, env) {
			t.Errorf("%q is taken for a sandboxed browser", id)
		}
	}
}
