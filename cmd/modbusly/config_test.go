package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain points the user configuration directory of every test at an
// empty temporary directory, so that no test reads or writes the
// developer's own configuration file or devices.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "modbusly-test-config-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	userConfigDir = func() (string, error) { return dir, nil }
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// writeConfig writes content as the configuration file of a new directory
// and returns the directory.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// freeLoopbackAddr returns a loopback address with a port that was free a
// moment ago.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestParseConfig(t *testing.T) {
	listen := func(cfg fileConfig) string {
		if cfg.Listen == nil {
			return "<absent>"
		}
		return *cfg.Listen
	}
	valid := []struct {
		name, content, want string
	}{
		{"listen address", `{"listen": "127.0.0.1:8080"}`, "127.0.0.1:8080"},
		{"surrounded by white space", "\n  {\"listen\": \"localhost:9000\"}\n", "localhost:9000"},
		{"empty object", `{}`, "<absent>"},
		{"null listen", `{"listen": null}`, "<absent>"},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := parseConfig([]byte(tt.content))
			if err != nil {
				t.Fatalf("parseConfig(%q) = %v", tt.content, err)
			}
			if got := listen(cfg); got != tt.want {
				t.Errorf("listen = %q, want %q", got, tt.want)
			}
		})
	}

	invalid := []struct {
		name, content, wantErr string
	}{
		{"empty file", ``, "not valid JSON"},
		{"not JSON", `listen = 8080`, "not valid JSON"},
		{"array", `["127.0.0.1:8080"]`, "must be a JSON object"},
		{"string", `"127.0.0.1:8080"`, "must be a JSON object"},
		{"null", `null`, "must be a JSON object"},
		{"two objects", `{} {}`, "not valid JSON"},
		{"unknown field", `{"port": 8080}`, `unknown field "port"`},
		{"allow-remote is not a setting", `{"allowRemote": true}`, `unknown field "allowRemote"`},
		{"listen of the wrong type", `{"listen": 8080}`, "cannot unmarshal number"},
		{"empty listen", `{"listen": ""}`, "must not be empty"},
		{"too large", `{"listen": "` + strings.Repeat("x", maxConfigBytes) + `"}`, "larger than"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseConfig([]byte(tt.content))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("parseConfig(%.40q) = %v, want an error containing %q", tt.content, err, tt.wantErr)
			}
		})
	}
}

func TestLoadConfig_missingFileIsNoError(t *testing.T) {
	dir := t.TempDir()

	cfg, path, err := loadConfig(dir)

	if err != nil || cfg.Listen != nil {
		t.Errorf("loadConfig(empty directory) = %+v, %v; want no settings and no error", cfg, err)
	}
	if want := filepath.Join(dir, configFileName); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
}

func TestRun_listenFromConfigFile(t *testing.T) {
	addr := freeLoopbackAddr(t)
	dir := writeConfig(t, `{"listen": "`+addr+`"}`)

	s := startServer(t, map[string]string{configDirEnv: dir})

	if want := "http://" + addr + "/session?token="; !strings.HasPrefix(s.launchURL, want) {
		t.Errorf("launch URL %q, want the address of the configuration file %s", s.launchURL, addr)
	}
	if !strings.Contains(s.output.String(), filepath.Join(dir, configFileName)) {
		t.Errorf("startup output does not name the configuration file:\n%s", s.output)
	}
	s.login(t, s.launchURL)
}

func TestRun_listenFromConfigFileInUserConfigDir(t *testing.T) {
	base := t.TempDir()
	saved := userConfigDir
	userConfigDir = func() (string, error) { return base, nil }
	t.Cleanup(func() { userConfigDir = saved })
	addr := freeLoopbackAddr(t)
	if err := os.MkdirAll(filepath.Join(base, "modbusly"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "modbusly", configFileName), []byte(`{"listen": "`+addr+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := startServer(t, nil)

	if !strings.HasPrefix(s.launchURL, "http://"+addr+"/") {
		t.Errorf("launch URL %q, want %s from the configuration file in the user configuration directory", s.launchURL, addr)
	}
}

func TestRun_environmentAndFlagOverrideConfigFile(t *testing.T) {
	// The file alone would be refused: it names a non-loopback address
	// without --allow-remote.
	dir := writeConfig(t, `{"listen": "0.0.0.0:7502"}`)

	t.Run("environment", func(t *testing.T) {
		s := startServer(t, map[string]string{configDirEnv: dir, listenEnv: "127.0.0.1:0"})
		s.login(t, s.launchURL)
	})
	t.Run("flag", func(t *testing.T) {
		s := startServer(t, nil, "--config-dir", dir, "--listen", "127.0.0.1:0")
		s.login(t, s.launchURL)
	})
}

func TestRun_configFileCannotExpose(t *testing.T) {
	dir := writeConfig(t, `{"listen": "0.0.0.0:7502"}`)

	code, _, stderr := runWithEnv(t, map[string]string{configDirEnv: dir})

	if code != exitUsage {
		t.Errorf("exit code = %d, want %d", code, exitUsage)
	}
	for _, want := range []string{filepath.Join(dir, configFileName), `"listen"`, "needs --allow-remote"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want it to contain %q", stderr, want)
		}
	}
}

func TestRun_invalidConfigFileStopsTheStart(t *testing.T) {
	dir := writeConfig(t, `{"port": 8080}`)

	code, _, stderr := runForTest(t, "--config-dir", dir, "--listen", "127.0.0.1:0")

	if code != exitUsage {
		t.Errorf("exit code = %d, want %d", code, exitUsage)
	}
	for _, want := range []string{filepath.Join(dir, configFileName), `unknown field "port"`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want it to contain %q", stderr, want)
		}
	}
}

func TestRun_listenFromConfigFileIsNotReplaced(t *testing.T) {
	// A port chosen in the file is never swapped for another one: when it
	// is in use, the start fails.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dir := writeConfig(t, `{"listen": "`+ln.Addr().String()+`"}`)

	code, _, stderr := runWithEnv(t, map[string]string{configDirEnv: dir})

	if code != exitError || !strings.Contains(stderr, "cannot listen on "+ln.Addr().String()) {
		t.Errorf("exit code %d, stderr %q; want a failed start on %s", code, stderr, ln.Addr())
	}
}

func TestRun_healthcheckUsesConfigFile(t *testing.T) {
	s := startServer(t, nil, "--listen", "127.0.0.1:0")
	addr := strings.TrimPrefix(s.base(), "http://")
	dir := writeConfig(t, `{"listen": "`+addr+`"}`)

	code, stdout, stderr := runWithEnv(t, map[string]string{configDirEnv: dir}, "healthcheck")

	if code != exitOK || !strings.Contains(stdout, "serving on http://"+addr+"/") {
		t.Errorf("exit code %d, stdout %q, stderr %q; want success for %s from the configuration file", code, stdout, stderr, addr)
	}
	bad := writeConfig(t, `{"listen": 1}`)
	if code, _, stderr := runWithEnv(t, map[string]string{configDirEnv: bad}, "healthcheck"); code != exitUsage || !strings.Contains(stderr, configFileName) {
		t.Errorf("invalid file: exit code %d, stderr %q; want a usage error naming the file", code, stderr)
	}
}
