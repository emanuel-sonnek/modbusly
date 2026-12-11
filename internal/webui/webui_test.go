package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

const testIndex = `<!doctype html><title>test</title><script type="module" src="/assets/index-abc123.js"></script>`

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":              {Data: []byte(testIndex)},
		"favicon.svg":             {Data: []byte("<svg></svg>")},
		"third-party-licenses.md": {Data: []byte("# Licenses")},
		"assets/index-abc123.js":  {Data: []byte("console.log(1)")},
		"assets/index-abc123.css": {Data: []byte("body{}")},
		"assets/font.unknown":     {Data: []byte{0, 1}},
	}
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHandler_servesFiles(t *testing.T) {
	tests := []struct {
		name      string
		target    string
		wantBody  string
		wantType  string
		wantCache string
	}{
		{name: "root serves index.html revalidated on every request", target: "/", wantBody: testIndex, wantType: "text/html; charset=utf-8", wantCache: "no-cache"},
		{name: "index.html is served directly", target: "/index.html", wantBody: testIndex, wantType: "text/html; charset=utf-8", wantCache: "no-cache"},
		{name: "hashed script is cached permanently", target: "/assets/index-abc123.js", wantBody: "console.log(1)", wantType: "text/javascript; charset=utf-8", wantCache: "public, max-age=31536000, immutable"},
		{name: "hashed stylesheet is cached permanently", target: "/assets/index-abc123.css", wantBody: "body{}", wantType: "text/css; charset=utf-8", wantCache: "public, max-age=31536000, immutable"},
		{name: "unhashed public file is revalidated", target: "/favicon.svg", wantBody: "<svg></svg>", wantType: "image/svg+xml", wantCache: "no-cache"},
		{name: "license notices are served as Markdown text", target: "/third-party-licenses.md", wantBody: "# Licenses", wantType: "text/markdown; charset=utf-8", wantCache: "no-cache"},
		{name: "unknown extension is served as octet stream", target: "/assets/font.unknown", wantBody: "\x00\x01", wantType: "application/octet-stream", wantCache: "public, max-age=31536000, immutable"},
		{name: "client-side route falls back to index.html", target: "/connections/42/data", wantBody: testIndex, wantType: "text/html; charset=utf-8", wantCache: "no-cache"},
		{name: "directory is not listed but treated as a route", target: "/assets/", wantBody: testIndex, wantType: "text/html; charset=utf-8", wantCache: "no-cache"},
		{name: "dot segments cannot leave the root", target: "/assets/../../index.html", wantBody: testIndex, wantType: "text/html; charset=utf-8", wantCache: "no-cache"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := get(t, Handler(testAssets()), http.MethodGet, tt.target)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
			if got := rec.Header().Get("Content-Type"); got != tt.wantType {
				t.Errorf("Content-Type = %q, want %q", got, tt.wantType)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
		})
	}
}

func TestHandler_missingFileWithExtensionIsNotFound(t *testing.T) {
	for _, target := range []string{"/assets/missing.js", "/favicon.ico", "/robots.txt"} {
		t.Run(target, func(t *testing.T) {
			rec := get(t, Handler(testAssets()), http.MethodGet, target)

			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "<!doctype html>") {
				t.Error("missing asset was answered with index.html")
			}
		})
	}
}

func TestHandler_headReturnsHeadersWithoutBody(t *testing.T) {
	rec := get(t, Handler(testAssets()), http.MethodHead, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body length = %d, want 0", rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/html", got)
	}
}

func TestHandler_rejectsUnsafeMethods(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			rec := get(t, Handler(testAssets()), method, "/")

			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want 405", rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
				t.Errorf("Allow = %q, want %q", got, "GET, HEAD")
			}
		})
	}
}

func TestHandler_withoutIndexIsNotFound(t *testing.T) {
	rec := get(t, Handler(fstest.MapFS{}), http.MethodGet, "/")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// TestAssets checks the assets compiled into this test binary: the
// placeholder by default, the Vite build with -tags embedui.
func TestAssets(t *testing.T) {
	assets := Assets()
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatalf("index.html: %v", err)
	}
	if !strings.Contains(string(index), `<html lang="en">`) {
		t.Error(`index.html does not declare <html lang="en">`)
	}
	// The Content-Security-Policy blocks inline scripts and styles.
	for _, tag := range regexp.MustCompile(`<script\b[^>]*>`).FindAllString(string(index), -1) {
		if !strings.Contains(tag, " src=") {
			t.Errorf("index.html contains an inline script: %s", tag)
		}
	}
	if regexp.MustCompile(`<style\b|\sstyle=`).MatchString(string(index)) {
		t.Error("index.html contains an inline style")
	}

	refs := regexp.MustCompile(`(?:src|href)="/(assets/[^"]+)"`).FindAllStringSubmatch(string(index), -1)
	if Embedded && len(refs) == 0 {
		t.Fatal("embedded index.html references no files under /assets/")
	}
	for _, ref := range refs {
		if _, err := fs.Stat(assets, ref[1]); err != nil {
			t.Errorf("index.html references %s, which is not embedded: %v", ref[1], err)
		}
	}
}
