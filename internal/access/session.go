package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/problem"
)

// Session authentication (ADR 0001, docs/security.md item 5).
const (
	// CookieName is the session cookie.
	CookieName = "modbusly_session"
	// MinTokenLength is the shortest launch token accepted from
	// --token or MODBUSLY_TOKEN.
	MinTokenLength = 32
	// DefaultIdleTimeout ends a session that made no request for this
	// long.
	DefaultIdleTimeout = 12 * time.Hour
	// DefaultMaxSessions is the number of sessions kept at once; opening
	// the launch URL once more ends the least recently used session.
	DefaultMaxSessions = 8
)

// secretBytes is the size of generated launch tokens and session cookies:
// 256 bits from crypto/rand.
const secretBytes = 32

// NewToken returns a random launch token of 256 bits, encoded as 43
// URL-safe characters.
func NewToken() string {
	// crypto/rand.Read never returns an error since Go 1.24; it crashes
	// the program instead if the system has no randomness.
	b := make([]byte, secretBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// newID returns a random identifier of 128 bits as 32 hexadecimal digits.
func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Session describes an authenticated browser session. ID is a random
// public identifier that owns the session's resources; it is not the
// cookie value, which never leaves this package.
type Session struct {
	ID      string
	Created time.Time
	// Expires is when the session ends unless it is used again.
	Expires time.Time
}

// SessionsConfig configures Sessions.
type SessionsConfig struct {
	// Token is the launch token; at least MinTokenLength characters.
	Token string
	// IdleTimeout ends a session that made no request for this long.
	// Zero means DefaultIdleTimeout.
	IdleTimeout time.Duration
	// MaxSessions is the number of sessions kept at once. Zero means
	// DefaultMaxSessions.
	MaxSessions int
	// OnStart is called with the ID of every new session before its
	// cookie is set; OnEnd with the ID of every session that ends. Both
	// are called without locks held and may be nil.
	OnStart func(id string)
	OnEnd   func(id string)
	// Logger receives security events. Nil discards them.
	Logger *slog.Logger
	// Now returns the current time; nil means time.Now. Tests set it.
	Now func() time.Time
}

// Sessions exchanges the launch token for session cookies and checks them.
// Sessions live in memory only, so all of them end with the process.
type Sessions struct {
	token   [sha256.Size]byte
	idle    time.Duration
	max     int
	onStart func(string)
	onEnd   func(string)
	logger  *slog.Logger
	now     func() time.Time

	mu sync.Mutex
	// byKey maps the SHA-256 of a cookie value to its session, so that
	// cookie values are not kept and lookups do not compare secrets.
	byKey map[[sha256.Size]byte]*entry
}

type entry struct {
	session  Session
	lastSeen time.Time
}

// NewSessions returns the session store for cfg.
func NewSessions(cfg SessionsConfig) (*Sessions, error) {
	if len(cfg.Token) < MinTokenLength {
		return nil, fmt.Errorf("access: the launch token must have at least %d characters", MinTokenLength)
	}
	s := &Sessions{
		token:   sha256.Sum256([]byte(cfg.Token)),
		idle:    cfg.IdleTimeout,
		max:     cfg.MaxSessions,
		onStart: cfg.OnStart,
		onEnd:   cfg.OnEnd,
		logger:  cfg.Logger,
		now:     cfg.Now,
		byKey:   map[[sha256.Size]byte]*entry{},
	}
	if s.idle <= 0 {
		s.idle = DefaultIdleTimeout
	}
	if s.max <= 0 {
		s.max = DefaultMaxSessions
	}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s, nil
}

// IdleTimeout returns how long a session lasts without requests.
func (s *Sessions) IdleTimeout() time.Duration { return s.idle }

// Exchange handles GET /session?token=…: with the right launch token it
// starts a session, sets its cookie and redirects to the web interface, so
// that the token leaves the address bar. The token is compared in constant
// time, as SHA-256 digests of equal length.
func (s *Sessions) Exchange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	given := sha256.Sum256([]byte(r.URL.Query().Get("token")))
	if subtle.ConstantTimeCompare(given[:], s.token[:]) != 1 {
		s.logger.Warn("launch token rejected", "remote", r.RemoteAddr)
		problem.Write(w, http.StatusForbidden, "invalid_token",
			"the launch token is missing or wrong; open the address printed when Modbusly started")
		return
	}

	value := NewToken()
	sess := s.start(sha256.Sum256([]byte(value)))
	s.logger.Info("session started", "session", sess.ID, "remote", r.RemoteAddr)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// start creates a session for the cookie digest key. Expired sessions end
// first; when the store is still full, the least recently used one ends.
func (s *Sessions) start(key [sha256.Size]byte) Session {
	now := s.now()
	sess := Session{ID: newID(), Created: now, Expires: now.Add(s.idle)}
	// OnStart runs before the session can be found, so that every request
	// of the session sees its resources prepared.
	if s.onStart != nil {
		s.onStart(sess.ID)
	}

	s.mu.Lock()
	expired := s.sweepLocked(now)
	var evicted []string
	if len(s.byKey) >= s.max {
		var oldestKey [sha256.Size]byte
		var oldest *entry
		for k, e := range s.byKey {
			if oldest == nil || e.lastSeen.Before(oldest.lastSeen) {
				oldestKey, oldest = k, e
			}
		}
		delete(s.byKey, oldestKey)
		evicted = append(evicted, oldest.session.ID)
	}
	s.byKey[key] = &entry{session: sess, lastSeen: now}
	s.mu.Unlock()

	s.ended(expired, "idle timeout")
	s.ended(evicted, "session limit reached")
	return sess
}

// ended reports the end of the sessions ids.
func (s *Sessions) ended(ids []string, reason string) {
	for _, id := range ids {
		s.logger.Info("session ended", "session", id, "reason", reason)
		if s.onEnd != nil {
			s.onEnd(id)
		}
	}
}

// Sweep ends every session that has been idle for longer than the idle
// timeout. Expired sessions are also refused when used; Sweep releases
// the resources of those that are not used again.
func (s *Sessions) Sweep() {
	s.ended(s.sweep(s.now()), "idle timeout")
}

// sweep removes the sessions that expired by now and returns their IDs.
func (s *Sessions) sweep(now time.Time) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sweepLocked(now)
}

// sweepLocked is sweep for a caller that holds s.mu.
func (s *Sessions) sweepLocked(now time.Time) []string {
	var ids []string
	for k, e := range s.byKey {
		if !now.Before(e.lastSeen.Add(s.idle)) {
			delete(s.byKey, k)
			ids = append(ids, e.session.ID)
		}
	}
	return ids
}

// EndAll ends every session, at shutdown.
func (s *Sessions) EndAll() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.byKey))
	for k, e := range s.byKey {
		delete(s.byKey, k)
		ids = append(ids, e.session.ID)
	}
	s.mu.Unlock()
	s.ended(ids, "shutdown")
}

// Len returns the number of sessions.
func (s *Sessions) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byKey)
}

// lookup returns the session of a cookie value and marks it used. An
// expired session ends.
func (s *Sessions) lookup(value string) (Session, bool) {
	key := sha256.Sum256([]byte(value))
	now := s.now()
	s.mu.Lock()
	e, ok := s.byKey[key]
	if !ok {
		s.mu.Unlock()
		return Session{}, false
	}
	if !now.Before(e.lastSeen.Add(s.idle)) {
		delete(s.byKey, key)
		s.mu.Unlock()
		s.ended([]string{e.session.ID}, "idle timeout")
		return Session{}, false
	}
	e.lastSeen = now
	e.session.Expires = now.Add(s.idle)
	sess := e.session
	s.mu.Unlock()
	return sess, true
}

// Require serves only requests with a valid session cookie and passes the
// session to next in the request context. Other requests get 401.
func (s *Sessions) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(CookieName)
		var sess Session
		ok := false
		if err == nil {
			sess, ok = s.lookup(c.Value)
		}
		if !ok {
			s.logger.Warn("request without valid session refused", "method", r.Method, "path", r.URL.Path, "remote", r.RemoteAddr)
			problem.Write(w, http.StatusUnauthorized, "session_required",
				"no valid session; open the address printed when Modbusly started")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, sess)))
	})
}

// End ends the session of the request, which Require has checked, and
// removes its cookie.
func (s *Sessions) End(w http.ResponseWriter, r *http.Request) error {
	sess, ok := FromContext(r.Context())
	if !ok {
		return errors.New("access: no session in the request context")
	}
	s.mu.Lock()
	var found bool
	for k, e := range s.byKey {
		if e.session.ID == sess.ID {
			delete(s.byKey, k)
			found = true
			break
		}
	}
	s.mu.Unlock()
	if found {
		s.ended([]string{sess.ID}, "ended by the user")
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
	return nil
}

type sessionKey struct{}

// FromContext returns the session that Require stored in ctx.
func FromContext(ctx context.Context) (Session, bool) {
	sess, ok := ctx.Value(sessionKey{}).(Session)
	return sess, ok
}
