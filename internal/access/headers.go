// Package access holds the controls that protect the HTTP server from other
// web pages, other local users and other hosts (docs/security.md,
// "Browser-facing protections"; ADR 0001): response headers, the Host and
// Origin checks of Policy, and session authentication with the launch
// token in Sessions.
package access

import "net/http"

// ContentSecurityPolicy allows only resources from the server's own origin, so
// the frontend must not rely on inline scripts or styles.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; " +
	"form-action 'self'"

// SecurityHeaders sets the response headers listed in docs/security.md on
// every response before calling next.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
