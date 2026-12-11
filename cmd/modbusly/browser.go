package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// noBrowserEnv set to any value other than "", "0" or "false" has the
// effect of --no-browser.
const noBrowserEnv = "MODBUSLY_NO_BROWSER"

// launchFilePattern names the start file in the temporary directory.
const launchFilePattern = "modbusly-start-*.html"

// launcher opens a file in the user's default browser. A variable, so that
// tests never start a browser.
var launcher = startDefaultBrowser

// getenvFunc reads the environment, as passed to run.
type getenvFunc func(string) string

// noBrowserFromEnv reports whether the environment turns opening the
// browser off.
func noBrowserFromEnv(getenv getenvFunc) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(noBrowserEnv))) {
	case "", "0", "false":
		return false
	}
	return true
}

// openBrowser opens the launch URL in the default browser without putting
// the token on any command line: the token would otherwise be visible in
// the process list, for the opener and, for as long as it runs, the
// browser (ADR 0001). Instead it writes a start file that only this user
// can read and that forwards to the launch URL, and opens that file, as
// Jupyter does. It returns a function that removes the file; call it when
// Modbusly stops. Opening is best effort: it reports why it did not open
// the browser, and the printed launch URL stays the way in.
func openBrowser(getenv getenvFunc, launchURL string) (cleanup func(), err error) {
	cleanup = func() {}
	if reason := browserUnavailable(getenv); reason != "" {
		return cleanup, errors.New(reason)
	}
	f, err := os.CreateTemp("", launchFilePattern) // mode 0600
	if err != nil {
		return cleanup, fmt.Errorf("cannot write the start file: %w", err)
	}
	path := f.Name()
	cleanup = func() { _ = os.Remove(path) }
	_, werr := f.WriteString(launchPage(launchURL))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		cleanup()
		return func() {}, fmt.Errorf("cannot write the start file: %w", werr)
	}
	if err := launcher(path); err != nil {
		cleanup()
		return func() {}, err
	}
	return cleanup, nil
}

// launchPage is the start file: it forwards to the launch URL at once and
// offers a link in case forwarding is blocked.
func launchPage(launchURL string) string {
	u := html.EscapeString(launchURL)
	return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0;url=` + u + `">
<title>Starting Modbusly</title>
</head>
<body>
<p><a href="` + u + `" rel="noreferrer">Open Modbusly</a></p>
</body>
</html>
`
}

// browserUnavailable returns why no browser can be opened from here, or
// "" when one can be tried. On Linux and the BSDs it needs a graphical
// session, and the start file cannot be read by a browser installed as a
// Snap or Flatpak package, which sees a private temporary directory.
func browserUnavailable(getenv getenvFunc) string {
	switch runtime.GOOS {
	case "windows", "darwin":
		return ""
	}
	if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return "no graphical session"
	}
	if id := defaultBrowserID(); id != "" && sandboxedBrowser(id, getenv) {
		return "the default browser runs in a sandbox (Snap or Flatpak) and cannot open the start file"
	}
	return ""
}

// defaultBrowserID returns the desktop file of the default browser, such
// as firefox_firefox.desktop, or "" when it cannot be found out.
func defaultBrowserID() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "xdg-settings", "get", "default-web-browser").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// sandboxedBrowser reports whether the desktop file id belongs to a Snap or
// Flatpak package, by where the package manager exports desktop files.
func sandboxedBrowser(id string, getenv getenvFunc) bool {
	if id == "" || strings.ContainsAny(id, `/\`) {
		return false
	}
	dirs := []string{
		"/var/lib/snapd/desktop/applications",
		"/var/lib/flatpak/exports/share/applications",
	}
	if home := getenv("HOME"); home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/share/flatpak/exports/share/applications"))
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, id)); err == nil {
			return true
		}
	}
	return false
}

// startDefaultBrowser asks the operating system to open the file at path
// with the program registered for HTML files. It does not wait for the
// browser; the opener is reaped in the background.
func startDefaultBrowser(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u.String())
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start the browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
