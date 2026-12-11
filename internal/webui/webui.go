// Package webui serves the frontend that is embedded into the binary.
//
// Builds with the build tag embedui embed the Vite output from
// internal/webui/dist, which scripts/build.sh creates before compiling. Builds
// without the tag embed a committed placeholder page instead, so that go
// build and go test work on a clean checkout without Node.js.
package webui

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// Content types are fixed here rather than taken from the operating system's
// MIME database, which differs between hosts (on Windows the registry can map
// .js to text/plain, which browsers refuse to execute under nosniff).
var contentTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".html":  "text/html; charset=utf-8",
	".ico":   "image/x-icon",
	".js":    "text/javascript; charset=utf-8",
	".json":  "application/json",
	".map":   "application/json",
	".md":    "text/markdown; charset=utf-8",
	".png":   "image/png",
	".svg":   "image/svg+xml",
	".txt":   "text/plain; charset=utf-8",
	".webp":  "image/webp",
	".woff2": "font/woff2",
}

// Assets returns the embedded frontend, rooted so that index.html is at the
// top level.
func Assets() fs.FS {
	sub, err := fs.Sub(embedded, embeddedDir)
	if err != nil {
		// fs.Sub fails only for an invalid directory name, which is a constant.
		panic(err)
	}
	return sub
}

// Handler serves the single-page application in fsys for GET and HEAD
// requests.
//
// Existing files are served as they are. Vite writes content-hashed file
// names under assets/, so those are cached permanently; everything else is
// revalidated on every request. A path without a file extension that matches
// no file is a client-side route and gets index.html. A missing path with an
// extension gets 404, so that a missing script never turns into an HTML page.
// Directories are never listed.
func Handler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		data, err := readFile(fsys, name)
		if errors.Is(err, fs.ErrNotExist) && path.Ext(name) == "" {
			name = "index.html"
			data, err = readFile(fsys, name)
		}
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		contentType, ok := contentTypes[path.Ext(name)]
		if !ok {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		// Embedded files have no modification time; the zero time makes
		// ServeContent omit Last-Modified.
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}

// readFile reads a regular file and reports directories as not existing.
func readFile(fsys fs.FS, name string) ([]byte, error) {
	info, err := fs.Stat(fsys, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	return fs.ReadFile(fsys, name)
}
