package access

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "0123456789abcdef0123456789abcdef-test"

// fakeClock is a settable time source.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// hooks records the sessions started and ended.
type hooks struct {
	mu      sync.Mutex
	started []string
	ended   []string
}

func (h *hooks) onStart(id string) { h.mu.Lock(); h.started = append(h.started, id); h.mu.Unlock() }
func (h *hooks) onEnd(id string)   { h.mu.Lock(); h.ended = append(h.ended, id); h.mu.Unlock() }

func (h *hooks) endedIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.ended)
}

func newTestSessions(t *testing.T, cfg SessionsConfig) (*Sessions, *fakeClock, *hooks) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)}
	h := &hooks{}
	if cfg.Token == "" {
		cfg.Token = testToken
	}
	cfg.Now, cfg.OnStart, cfg.OnEnd = clock.Now, h.onStart, h.onEnd
	s, err := NewSessions(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s, clock, h
}

// exchange opens the launch URL with token and returns the response.
func exchange(s *Sessions, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/session?token="+url.QueryEscape(token), nil)
	rec := httptest.NewRecorder()
	s.Exchange(rec, req)
	return rec
}

// login exchanges the right token and returns the session cookie.
func login(t *testing.T, s *Sessions) *http.Cookie {
	t.Helper()
	rec := exchange(s, testToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("exchange status = %d, want 303", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatal("exchange set no session cookie")
	return nil
}

// callAPI sends a request with cookie through Require and returns the
// response and the session the handler saw.
func callAPI(s *Sessions, cookie *http.Cookie) (*httptest.ResponseRecorder, Session, bool) {
	var seen Session
	var reached bool
	h := s.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, reached = FromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, seen, reached
}

func TestNewToken(t *testing.T) {
	a, b := NewToken(), NewToken()
	if len(a) != 43 || strings.ContainsAny(a, "+/=") {
		t.Errorf("token %q, want 43 URL-safe characters (256 bits)", a)
	}
	if a == b {
		t.Error("two tokens are equal")
	}
}

func TestNewSessions_rejectsShortTokens(t *testing.T) {
	if _, err := NewSessions(SessionsConfig{Token: strings.Repeat("x", MinTokenLength-1)}); err == nil {
		t.Errorf("a token of %d characters was accepted", MinTokenLength-1)
	}
	if _, err := NewSessions(SessionsConfig{Token: strings.Repeat("x", MinTokenLength)}); err != nil {
		t.Errorf("a token of %d characters was refused: %v", MinTokenLength, err)
	}
}

func TestSessions_Exchange(t *testing.T) {
	t.Run("the launch token starts a session with a strict cookie", func(t *testing.T) {
		s, _, h := newTestSessions(t, SessionsConfig{})
		rec := exchange(s, testToken)

		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
			t.Fatalf("status %d, Location %q; want 303 to /", rec.Code, rec.Header().Get("Location"))
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Error("the exchange response may be cached")
		}
		raw := rec.Header().Get("Set-Cookie")
		for _, attr := range []string{CookieName + "=", "Path=/", "HttpOnly", "SameSite=Strict"} {
			if !strings.Contains(raw, attr) {
				t.Errorf("Set-Cookie %q lacks %q", raw, attr)
			}
		}
		for _, attr := range []string{"Domain=", "Secure", testToken} {
			if strings.Contains(raw, attr) {
				t.Errorf("Set-Cookie %q contains %q", raw, attr)
			}
		}
		if s.Len() != 1 || len(h.started) != 1 {
			t.Errorf("sessions = %d, started = %v; want one", s.Len(), h.started)
		}
	})

	t.Run("the cookie is Secure when served over TLS", func(t *testing.T) {
		s, _, _ := newTestSessions(t, SessionsConfig{})
		req := httptest.NewRequest(http.MethodGet, "https://modbusly.example/session?token="+testToken, nil)
		rec := httptest.NewRecorder()
		s.Exchange(rec, req)
		if !strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
			t.Errorf("Set-Cookie %q, want Secure", rec.Header().Get("Set-Cookie"))
		}
	})

	for _, token := range []string{"", "wrong", testToken[:len(testToken)-1], testToken + "x", strings.ToUpper(testToken)} {
		t.Run("rejects token "+token, func(t *testing.T) {
			s, _, h := newTestSessions(t, SessionsConfig{})
			rec := exchange(s, token)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
			if rec.Header().Get("Set-Cookie") != "" || s.Len() != 0 || len(h.started) != 0 {
				t.Error("a wrong token started a session")
			}
			if strings.Contains(rec.Body.String(), testToken) {
				t.Error("the response reveals the token")
			}
		})
	}

	t.Run("every exchange starts a new session with a new cookie", func(t *testing.T) {
		s, _, _ := newTestSessions(t, SessionsConfig{})
		a, b := login(t, s), login(t, s)
		if a.Value == b.Value {
			t.Error("two exchanges returned the same cookie")
		}
		_, sa, _ := callAPI(s, a)
		_, sb, _ := callAPI(s, b)
		if sa.ID == sb.ID || sa.ID == "" || sa.ID == a.Value {
			t.Errorf("session IDs %q and %q, want distinct IDs that differ from the cookie", sa.ID, sb.ID)
		}
	})
}

func TestSessions_Require(t *testing.T) {
	s, clock, h := newTestSessions(t, SessionsConfig{IdleTimeout: time.Hour})
	cookie := login(t, s)

	t.Run("a valid cookie reaches the handler with its session", func(t *testing.T) {
		rec, sess, ok := callAPI(s, cookie)
		if rec.Code != http.StatusOK || !ok || sess.ID != h.started[0] {
			t.Errorf("status %d, session %+v; want 200 with the started session", rec.Code, sess)
		}
		if !sess.Expires.Equal(clock.Now().Add(time.Hour)) {
			t.Errorf("Expires = %v, want one idle timeout from now", sess.Expires)
		}
	})

	for name, c := range map[string]*http.Cookie{
		"no cookie":         nil,
		"an unknown cookie": {Name: CookieName, Value: NewToken()},
		"the launch token":  {Name: CookieName, Value: testToken},
		"an empty cookie":   {Name: CookieName, Value: ""},
	} {
		t.Run(name+" gets 401", func(t *testing.T) {
			rec, _, reached := callAPI(s, c)
			if rec.Code != http.StatusUnauthorized || reached {
				t.Fatalf("status %d, reached %v; want 401 before the handler", rec.Code, reached)
			}
			if code := problemCode(t, rec); code != "session_required" {
				t.Errorf("code = %q, want session_required", code)
			}
		})
	}

	t.Run("use keeps a session alive", func(t *testing.T) {
		clock.Advance(59 * time.Minute)
		if rec, _, _ := callAPI(s, cookie); rec.Code != http.StatusOK {
			t.Fatalf("status = %d after 59 minutes, want 200", rec.Code)
		}
		clock.Advance(59 * time.Minute)
		if rec, _, _ := callAPI(s, cookie); rec.Code != http.StatusOK {
			t.Fatalf("status = %d 59 minutes after the last use, want 200", rec.Code)
		}
	})

	t.Run("an idle session expires and ends", func(t *testing.T) {
		clock.Advance(time.Hour)
		if rec, _, _ := callAPI(s, cookie); rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d after the idle timeout, want 401", rec.Code)
		}
		if ended := h.endedIDs(); !slices.Equal(ended, h.started[:1]) {
			t.Errorf("ended = %v, want the expired session", ended)
		}
	})
}

func TestSessions_Sweep(t *testing.T) {
	s, clock, h := newTestSessions(t, SessionsConfig{IdleTimeout: time.Hour})
	old := login(t, s)
	clock.Advance(30 * time.Minute)
	fresh := login(t, s)
	clock.Advance(30 * time.Minute)

	s.Sweep()

	if ended := h.endedIDs(); !slices.Equal(ended, h.started[:1]) {
		t.Errorf("ended = %v, want only the idle session %v", ended, h.started[:1])
	}
	if rec, _, _ := callAPI(s, old); rec.Code != http.StatusUnauthorized {
		t.Errorf("swept session: status %d, want 401", rec.Code)
	}
	if rec, _, _ := callAPI(s, fresh); rec.Code != http.StatusOK {
		t.Errorf("active session: status %d, want 200", rec.Code)
	}
}

func TestSessions_limitEndsTheLeastRecentlyUsed(t *testing.T) {
	s, clock, h := newTestSessions(t, SessionsConfig{MaxSessions: 2})
	first := login(t, s)
	clock.Advance(time.Minute)
	second := login(t, s)
	clock.Advance(time.Minute)
	callAPI(s, first) // first is now the most recently used
	clock.Advance(time.Minute)

	third := login(t, s)

	if s.Len() != 2 {
		t.Errorf("sessions = %d, want 2", s.Len())
	}
	if ended := h.endedIDs(); !slices.Equal(ended, h.started[1:2]) {
		t.Errorf("ended = %v, want the least recently used %v", ended, h.started[1:2])
	}
	for name, c := range map[string]*http.Cookie{"first": first, "third": third} {
		if rec, _, _ := callAPI(s, c); rec.Code != http.StatusOK {
			t.Errorf("%s session: status %d, want 200", name, rec.Code)
		}
	}
	if rec, _, _ := callAPI(s, second); rec.Code != http.StatusUnauthorized {
		t.Errorf("evicted session: status %d, want 401", rec.Code)
	}
}

func TestSessions_End(t *testing.T) {
	s, _, h := newTestSessions(t, SessionsConfig{})
	cookie := login(t, s)
	other := login(t, s)

	var endErr error
	end := s.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endErr = s.End(w, r)
	}))
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/session", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	end.ServeHTTP(rec, req)

	if endErr != nil {
		t.Fatal(endErr)
	}
	if raw := rec.Header().Get("Set-Cookie"); !strings.Contains(raw, CookieName+"=;") || !strings.Contains(raw, "Max-Age=0") {
		t.Errorf("Set-Cookie = %q, want the cookie removed", raw)
	}
	if ended := h.endedIDs(); !slices.Equal(ended, h.started[:1]) {
		t.Errorf("ended = %v, want the session of the request", ended)
	}
	if rec, _, _ := callAPI(s, cookie); rec.Code != http.StatusUnauthorized {
		t.Errorf("ended session: status %d, want 401", rec.Code)
	}
	if rec, _, _ := callAPI(s, other); rec.Code != http.StatusOK {
		t.Errorf("other session: status %d, want 200", rec.Code)
	}

	s.EndAll()
	if s.Len() != 0 || len(h.endedIDs()) != 2 {
		t.Errorf("after EndAll: %d sessions, ended %v; want none left", s.Len(), h.endedIDs())
	}
}
