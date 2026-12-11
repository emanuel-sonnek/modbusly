package access

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/emanuel-sonnek/modbusly/internal/problem"
)

// Policy decides which Host and Origin header values the server accepts
// (docs/security.md, "Browser-facing protections", items 1–3). The zero
// value accepts nothing; create it with NewPolicy.
type Policy struct {
	hosts   map[string]bool // lower-case Host header values
	origins map[string]bool // lower-case Origin header values
	logger  *slog.Logger
}

// NewPolicy returns the policy for a server on port. It accepts the
// loopback names 127.0.0.1, localhost and [::1] with that port, and every
// entry of extraHosts, which come from --allowed-host. An entry is a host
// name or an IP address, optionally with a port. An entry without a port
// accepts the name with the server's port and without any port, which is
// what a browser sends through a reverse proxy on the default port; an
// entry with a port accepts exactly that.
//
// IP literals cannot be used for DNS rebinding, but they are still listed
// explicitly, so that the accepted names are exactly those the user chose.
// Refused requests are logged to logger; nil discards the log.
func NewPolicy(port uint16, extraHosts []string, logger *slog.Logger) (*Policy, error) {
	if port == 0 {
		return nil, errors.New("access: port must not be 0")
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	p := &Policy{hosts: map[string]bool{}, origins: map[string]bool{}, logger: logger}
	ps := strconv.Itoa(int(port))
	for _, h := range []string{"127.0.0.1", "localhost", "[::1]"} {
		p.allow(h + ":" + ps)
	}
	for _, e := range extraHosts {
		host, hostPort, err := parseAllowedHost(e)
		if err != nil {
			return nil, err
		}
		if hostPort != "" {
			p.allow(host + ":" + hostPort)
			continue
		}
		p.allow(host + ":" + ps)
		p.allow(host)
	}
	return p, nil
}

// allow accepts the Host value hostport and the origins that name it.
func (p *Policy) allow(hostport string) {
	hostport = strings.ToLower(hostport)
	p.hosts[hostport] = true
	p.origins["http://"+hostport] = true
	p.origins["https://"+hostport] = true
}

// parseAllowedHost splits an --allowed-host entry into the host as it
// appears in a Host header (IPv6 in brackets) and the port, which is empty
// if the entry has none.
func parseAllowedHost(entry string) (host, port string, err error) {
	bad := func(why string) (string, string, error) {
		return "", "", fmt.Errorf("access: allowed host %q: %s", entry, why)
	}
	if addr, err := netip.ParseAddr(entry); err == nil {
		// A bare IP address; an IPv6 address needs brackets in a Host
		// header.
		if addr.Is6() {
			return "[" + addr.String() + "]", "", nil
		}
		return addr.String(), "", nil
	}
	host = strings.TrimSuffix(strings.TrimPrefix(entry, "["), "]")
	if h, pt, err := net.SplitHostPort(entry); err == nil {
		n, perr := strconv.ParseUint(pt, 10, 16)
		if perr != nil || n == 0 || strconv.FormatUint(n, 10) != pt {
			return bad("port must be a number from 1 to 65535")
		}
		host, port = h, pt
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Is6() {
			return "[" + addr.String() + "]", port, nil
		}
		return addr.String(), port, nil
	}
	if !isHostName(host) {
		return bad("not a host name or IP address")
	}
	return strings.TrimSuffix(host, "."), port, nil
}

// isHostName reports whether s is a syntactically valid DNS host name of
// letters, digits, hyphens and dots (RFC 1123 §2.1), at most 253
// characters with labels of 1–63 characters.
func isHostName(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if c != '-' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
				return false
			}
		}
	}
	return true
}

// AllowsHost reports whether a request with this Host header value is
// accepted. Host names are compared without regard to case.
func (p *Policy) AllowsHost(host string) bool {
	return p.hosts[strings.ToLower(host)]
}

// CheckHost serves only requests whose Host header is allowed, against DNS
// rebinding: a page on an attacker's name that resolves to 127.0.0.1
// sends that name as Host. Other requests get 421 Misdirected Request
// before anything else happens.
func (p *Policy) CheckHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !p.AllowsHost(r.Host) {
			p.logger.Warn("request for a host name that is not allowed refused", "host", r.Host, "method", r.Method, "path", r.URL.Path, "remote", r.RemoteAddr)
			problem.Write(w, http.StatusMisdirectedRequest, "host_not_allowed",
				"this server does not serve the requested host name; open the address printed at startup, or allow the name with --allowed-host")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CheckOrigin protects API requests against cross-site use:
//
//   - An Origin header that is present must name an allowed origin.
//   - Requests with a method other than GET and HEAD must carry Origin;
//     browsers send it on every such request, cross-site or not.
//   - A Sec-Fetch-Site header that is present must be "same-origin".
//
// Requests failing a check get 403. It never sets CORS headers, so a
// cross-origin preflight fails as well.
func (p *Policy) CheckOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := func(code, detail string) {
			p.logger.Warn("cross-site request refused", "code", code, "origin", r.Header.Values("Origin"),
				"secFetchSite", r.Header.Values("Sec-Fetch-Site"), "method", r.Method, "path", r.URL.Path, "remote", r.RemoteAddr)
			problem.Write(w, http.StatusForbidden, code, detail)
		}
		origins := r.Header.Values("Origin")
		switch {
		case len(origins) > 1:
			refuse("origin_not_allowed", "the request carries more than one Origin header")
			return
		case len(origins) == 1 && !p.origins[strings.ToLower(origins[0])]:
			refuse("origin_not_allowed", "requests from this origin are not accepted")
			return
		case len(origins) == 0 && r.Method != http.MethodGet && r.Method != http.MethodHead:
			refuse("origin_required", "requests that change state must carry an Origin header")
			return
		}
		if site := r.Header.Values("Sec-Fetch-Site"); len(site) > 1 || len(site) == 1 && site[0] != "same-origin" {
			refuse("cross_site_request", "the request does not come from the Modbusly web interface")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// NoStore marks every response as not cacheable, for API responses and the
// session exchange, which carry device data or credentials.
func NoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
