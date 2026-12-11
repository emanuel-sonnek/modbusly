// Package problem writes error responses of the HTTP API as problem
// details (RFC 9457) with a stable, machine-readable code, so that the
// frontend never has to parse a message (docs/api.md, "Errors").
package problem

import (
	"encoding/json"
	"net/http"
)

// ContentType is the media type of a problem response (RFC 9457 §3).
const ContentType = "application/problem+json"

// Details is the body of a problem response. Type is always "about:blank"
// (RFC 9457 §4.2.1), so Title is the HTTP status text; Code tells the
// problems apart.
type Details struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	// Code is a stable identifier such as "session_required"; docs/api.md
	// lists every code.
	Code string `json:"code"`
	// Detail explains this occurrence for a human. It never contains
	// secrets, stack traces or internal addresses of the server.
	Detail string `json:"detail,omitempty"`
	// Field names the request field that is invalid, as a JSON field name,
	// when the problem concerns one.
	Field string `json:"field,omitempty"`
}

// Write sends a problem response with status, code and detail.
func Write(w http.ResponseWriter, status int, code, detail string) {
	WriteDetails(w, Details{Status: status, Code: code, Detail: detail})
}

// WriteDetails sends d as a problem response, filling in Type and Title.
func WriteDetails(w http.ResponseWriter, d Details) {
	d.Type = "about:blank"
	d.Title = http.StatusText(d.Status)
	h := w.Header()
	h.Set("Content-Type", ContentType)
	h.Set("Cache-Control", "no-store")
	h.Del("Content-Length")
	w.WriteHeader(d.Status)
	// The client may have gone away; there is nobody left to report a
	// failed write of the body to.
	_ = json.NewEncoder(w).Encode(d)
}
