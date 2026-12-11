// Package httpapi is the HTTP/JSON API of Modbusly under /api/v1, used by
// the bundled web interface and documented in docs/api.md. Handlers decode
// and validate requests, call the application layer in internal/session
// and encode its results; they never build or parse Modbus frames.
//
// NewHandler assembles the whole site: the access controls of
// internal/access in front of everything, the session exchange, the API
// and the web interface.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/problem"
	"github.com/emanuel-sonnek/modbusly/internal/session"
)

// MaxBodyBytes limits every request body (docs/security.md item 4).
const MaxBodyBytes = 64 << 10

// Config holds what the site handler needs.
type Config struct {
	Policy   *access.Policy
	Sessions *access.Sessions
	Manager  *session.Manager
	// Devices stores the saved devices; nil means they are unavailable
	// (no configuration directory).
	Devices *device.Store
	// UI serves the web interface for every path outside /api/ and
	// /session.
	UI      http.Handler
	Version string
	// Exposed reports that the server listens on a non-loopback address
	// (--allow-remote).
	Exposed bool
	Logger  *slog.Logger
}

// NewHandler returns the handler of the whole site. Every request passes
// the security headers and the Host check; /api/ additionally requires an
// allowed Origin and a session and is never cached.
func NewHandler(cfg Config) http.Handler {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	a := &api{cfg: cfg, sessions: cfg.Manager, logger: cfg.Logger}

	mux := http.NewServeMux()
	route(mux, "/api/v1/status", map[string]http.HandlerFunc{http.MethodGet: a.status})
	route(mux, "/api/v1/session", map[string]http.HandlerFunc{http.MethodDelete: a.endSession})
	route(mux, "/api/v1/connections", map[string]http.HandlerFunc{
		http.MethodGet:  a.listConnections,
		http.MethodPost: a.openConnection,
	})
	route(mux, "/api/v1/connections/{id}", map[string]http.HandlerFunc{
		http.MethodGet:    a.getConnection,
		http.MethodPatch:  a.patchConnection,
		http.MethodDelete: a.closeConnection,
	})
	route(mux, "/api/v1/connections/{id}/reconnect", map[string]http.HandlerFunc{http.MethodPost: a.reconnect})
	route(mux, "/api/v1/connections/{id}/read", map[string]http.HandlerFunc{http.MethodPost: a.read})
	route(mux, "/api/v1/connections/{id}/write", map[string]http.HandlerFunc{http.MethodPost: a.write})
	route(mux, "/api/v1/connections/{id}/journal", map[string]http.HandlerFunc{http.MethodGet: a.journal})
	route(mux, "/api/v1/connections/{id}/device-identification", map[string]http.HandlerFunc{http.MethodPost: a.deviceIdentification})
	route(mux, "/api/v1/connections/{id}/history", map[string]http.HandlerFunc{
		http.MethodGet:    a.history,
		http.MethodDelete: a.clearHistory,
	})
	route(mux, "/api/v1/connections/{id}/history/{seq}", map[string]http.HandlerFunc{http.MethodGet: a.historyEntry})
	route(mux, "/api/v1/recent-connections", map[string]http.HandlerFunc{
		http.MethodGet:    a.listRecent,
		http.MethodDelete: a.clearRecent,
	})
	route(mux, "/api/v1/devices", map[string]http.HandlerFunc{
		http.MethodGet:  a.listDevices,
		http.MethodPost: a.createDevice,
	})
	route(mux, "/api/v1/devices/{id}", map[string]http.HandlerFunc{
		http.MethodGet:    a.getDevice,
		http.MethodPut:    a.updateDevice,
		http.MethodDelete: a.deleteDevice,
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		problem.Write(w, http.StatusNotFound, "not_found", "no such API endpoint")
	})

	apiHandler := access.NoStore(cfg.Policy.CheckOrigin(cfg.Sessions.Require(mux)))

	site := http.NewServeMux()
	site.Handle("/api/", apiHandler)
	route(site, "/session", map[string]http.HandlerFunc{http.MethodGet: cfg.Sessions.Exchange})
	site.Handle("/", cfg.UI)
	return access.SecurityHeaders(cfg.Policy.CheckHost(site))
}

// route registers the handlers of path by method and answers every other
// method with 405 and an Allow header, as a problem response. GET also
// serves HEAD.
func route(mux *http.ServeMux, path string, handlers map[string]http.HandlerFunc) {
	var allow []string
	for method, h := range handlers {
		mux.HandleFunc(method+" "+path, h)
		allow = append(allow, method)
		if method == http.MethodGet {
			allow = append(allow, http.MethodHead)
		}
	}
	allowed := strings.Join(sortedMethods(allow), ", ")
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allowed)
		problem.Write(w, http.StatusMethodNotAllowed, "method_not_allowed", "this endpoint accepts "+allowed)
	})
}

// sortedMethods returns methods in a fixed order, for a stable Allow
// header.
func sortedMethods(methods []string) []string {
	order := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	var out []string
	for _, m := range order {
		for _, x := range methods {
			if x == m {
				out = append(out, m)
			}
		}
	}
	return out
}

// api holds the handlers.
type api struct {
	cfg      Config
	sessions *session.Manager
	logger   *slog.Logger
}

// owner returns the ID of the request's session, which Require has
// checked.
func owner(r *http.Request) string {
	s, _ := access.FromContext(r.Context())
	return s.ID
}

// decode reads the JSON body of r into v. It requires the media type
// application/json, at most MaxBodyBytes, exactly one JSON value and no
// unknown fields. On failure it has written the problem response and
// returns false.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		problem.Write(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "the request body must be JSON with Content-Type: application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	err = dec.Decode(v)
	if err == nil {
		// Exactly one value: anything after it, even another value, is
		// refused.
		if extra := dec.Decode(new(json.RawMessage)); !errors.Is(extra, io.EOF) {
			err = errTrailingData
			var mbe *http.MaxBytesError
			if errors.As(extra, &mbe) {
				err = extra
			}
		}
	}
	if err == nil {
		return true
	}

	var (
		mbe       *http.MaxBytesError
		typeErr   *json.UnmarshalTypeError
		syntaxErr *json.SyntaxError
	)
	switch {
	case errors.As(err, &mbe):
		problem.Write(w, http.StatusRequestEntityTooLarge, "body_too_large", "the request body exceeds 64 KiB")
	case errors.As(err, &typeErr):
		// Field is a path such as "coils.0"; requests are flat, so the
		// first element names the field.
		field, _, _ := strings.Cut(typeErr.Field, ".")
		problem.WriteDetails(w, problem.Details{
			Status: http.StatusBadRequest, Code: "invalid_field", Field: field,
			Detail: "has the wrong type or is out of range for " + typeErr.Type.String(),
		})
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
		problem.WriteDetails(w, problem.Details{
			Status: http.StatusBadRequest, Code: "unknown_field", Field: field,
			Detail: "the request contains a field this endpoint does not accept",
		})
	case errors.As(err, &syntaxErr), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, errTrailingData):
		problem.Write(w, http.StatusBadRequest, "invalid_json", "the request body is not a single valid JSON object")
	default:
		problem.Write(w, http.StatusBadRequest, "invalid_json", "the request body could not be read as JSON")
	}
	return false
}

var errTrailingData = errors.New("trailing data after the JSON value")

// writeJSON sends v with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A failed write means the client has gone; nothing more can be done.
	_ = json.NewEncoder(w).Encode(v)
}

// fail sends the problem response for an error of the application layer.
func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ve *session.ValidationError
	switch {
	case errors.As(err, &ve):
		problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: ve.Field, Detail: ve.Detail})
	case errors.Is(err, session.ErrNotFound):
		problem.Write(w, http.StatusNotFound, "connection_not_found", "no connection with this ID in this session")
	case errors.Is(err, session.ErrEntryNotFound):
		problem.Write(w, http.StatusNotFound, "history_entry_not_found", "no history entry with this ID on this connection")
	case errors.Is(err, session.ErrSessionEnded):
		problem.Write(w, http.StatusUnauthorized, "session_required", "the session has ended")
	case errors.Is(err, session.ErrShutdown):
		problem.Write(w, http.StatusServiceUnavailable, "shutting_down", "Modbusly is shutting down")
	case errors.Is(err, session.ErrConnectionLimit):
		problem.Write(w, http.StatusConflict, "connection_limit", "this session has the maximum number of connections; close one first")
	case errors.Is(err, session.ErrReadOnly):
		problem.Write(w, http.StatusConflict, "write_mode_read_only", "writes are not enabled on this connection; nothing was sent")
	case errors.Is(err, session.ErrRequestIDReused):
		problem.Write(w, http.StatusConflict, "request_id_reused", "this requestId was used for a different write; nothing was sent")
	case errors.Is(err, session.ErrWriteInProgress):
		problem.Write(w, http.StatusConflict, "write_in_progress", "a write with this requestId is still running; nothing was sent")
	default:
		a.logger.Error("API request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		problem.Write(w, http.StatusInternalServerError, "internal_error", "an internal error occurred")
	}
}

// status answers GET /api/v1/status.
func (a *api) status(w http.ResponseWriter, r *http.Request) {
	sess, _ := access.FromContext(r.Context())
	limits := a.sessions.Limits()
	writeJSON(w, http.StatusOK, statusDTO{
		Version: a.cfg.Version,
		Exposed: a.cfg.Exposed,
		Session: sessionDTO{ExpiresAt: timestamp(sess.Expires), IdleTimeoutSeconds: int(a.cfg.Sessions.IdleTimeout() / time.Second)},
		Limits: limitsDTO{
			MaxConnections:     limits.MaxConnections,
			JournalSize:        limits.JournalSize,
			HistorySize:        limits.HistorySize,
			MaxBodyBytes:       MaxBodyBytes,
			MaxRequestIDLength: session.MaxRequestIDLength,
			RecentConnections:  session.RecentSize,
			MaxDevices:         device.MaxDevices,
			MaxReads:           device.MaxReads,
		},
	})
}

// endSession answers DELETE /api/v1/session: the session ends, its
// connections are closed and its cookie is removed.
func (a *api) endSession(w http.ResponseWriter, r *http.Request) {
	if err := a.cfg.Sessions.End(w, r); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
