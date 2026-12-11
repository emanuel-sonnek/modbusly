package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// configFileName is the settings file in the configuration directory,
// next to the device file (docs/installation.md#configuration-file).
const configFileName = "config.json"

// maxConfigBytes bounds the configuration file that is read.
const maxConfigBytes = 64 << 10

// userConfigDir returns the user configuration directory. A variable, so
// that tests never read the developer's own configuration.
var userConfigDir = os.UserConfigDir

// fileConfig is the content of the configuration file. Every field is
// optional; a field that is absent leaves the default in place. Flags and
// environment variables take precedence over it. The file cannot enable
// --allow-remote: serving on the network always needs the flag.
type fileConfig struct {
	// Listen is the address and port to serve on, as --listen.
	Listen *string `json:"listen"`
}

// configDir returns the configuration directory: dir, made absolute, or
// the directory modbusly in the user configuration directory when dir is
// empty. It fails only when dir is empty and the system has no user
// configuration directory.
func configDir(dir string) (string, error) {
	if dir == "" {
		base, err := userConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "modbusly")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return dir, nil
}

// loadConfig reads the configuration file in dir and returns it with its
// path. A missing file is not an error: it yields the zero fileConfig. The
// file is read strictly, like the device file: one JSON object, no unknown
// fields, at most maxConfigBytes, and no empty values, so that a mistake
// stops the start instead of being ignored.
func loadConfig(dir string) (fileConfig, string, error) {
	path := filepath.Join(dir, configFileName)
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileConfig{}, path, nil
	}
	if err != nil {
		return fileConfig{}, path, fmt.Errorf("%s: %w", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return fileConfig{}, path, fmt.Errorf("%s: %w", path, err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		return fileConfig{}, path, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, path, nil
}

// parseConfig decodes the content of a configuration file.
func parseConfig(data []byte) (fileConfig, error) {
	if len(data) > maxConfigBytes {
		return fileConfig{}, fmt.Errorf("larger than %d bytes", maxConfigBytes)
	}
	var raw json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fileConfig{}, fmt.Errorf("not valid JSON: %w", err)
	}
	if len(raw) == 0 || raw[0] != '{' {
		return fileConfig{}, errors.New(`must be a JSON object, for example {"listen": "127.0.0.1:8080"}`)
	}
	var cfg fileConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return fileConfig{}, fmt.Errorf("%w (the only setting is \"listen\")", err)
	}
	if cfg.Listen != nil && *cfg.Listen == "" {
		return fileConfig{}, errors.New(`"listen" must not be empty; remove it to use the default`)
	}
	return cfg, nil
}
