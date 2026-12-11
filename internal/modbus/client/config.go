package client

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// Timeout defaults and limits (docs/compliance.md §8, docs/ux/workflows.md
// §1). The TCP guide leaves both to the client: the connect time limit
// "should be adapted to the real time constraint of the application" (TCP
// §4.3.2), and there is "deliberately NO specification of required response
// time" (TCP §4.4.1.4).
const (
	DefaultDialTimeout     = 3 * time.Second
	DefaultResponseTimeout = 2 * time.Second
	MinTimeout             = 100 * time.Millisecond
	MaxTimeout             = 60 * time.Second
)

// DefaultUnitID is the unit identifier recommended for a server connected
// directly to the TCP/IP network (TCP §4.4.1.2: "0xFF is recommended for the
// 'Unit Identifier' as non-significant value").
const DefaultUnitID uint8 = 0xFF

// TCP keep-alive settings (TCP §4.2.2, §4.3.2: SO-KEEPALIVE recommended). An
// idle half-open connection is detected after about Idle + Count × Interval,
// here one minute, instead of the two hours of traditional stacks; the
// probes are few enough not to drop connections on brief network faults.
const (
	keepAliveIdle     = 30 * time.Second
	keepAliveInterval = 10 * time.Second
	keepAliveCount    = 3
)

// ErrConfig is the kind of every error returned by Config.validate.
var ErrConfig = errors.New("invalid client configuration")

// Config describes the server endpoint and the timing of one connection.
type Config struct {
	// Address is the server endpoint as "host:port": an IPv4 address, an
	// IPv6 address in brackets or a host name, and a numeric port 1–65535
	// (registered port 502, TCP §4.2.1.2). Any address is allowed, including
	// private and loopback ones, because reaching devices on local networks
	// is the purpose of the client.
	Address string

	// UnitID is sent in every request (TCP §3.1.3). It has no default,
	// because 0 is a valid value (TCP §4.4.1.2); callers choose it
	// explicitly, usually DefaultUnitID for a directly connected server or
	// 1–247 for a device behind a gateway.
	UnitID uint8

	// DialTimeout bounds establishing the TCP connection, including name
	// resolution. Zero means DefaultDialTimeout; otherwise it must be
	// within MinTimeout and MaxTimeout.
	DialTimeout time.Duration

	// ResponseTimeout bounds a transaction from handing the request to TCP
	// until its response has arrived, and limits how long a frame may take
	// to arrive once its first byte has been received. Zero means
	// DefaultResponseTimeout; otherwise it must be within MinTimeout and
	// MaxTimeout.
	ResponseTimeout time.Duration
}

// withDefaults returns cfg with zero timeouts replaced by their defaults.
func (cfg Config) withDefaults() Config {
	if cfg.DialTimeout == 0 {
		cfg.DialTimeout = DefaultDialTimeout
	}
	if cfg.ResponseTimeout == 0 {
		cfg.ResponseTimeout = DefaultResponseTimeout
	}
	return cfg
}

// Validate reports whether New would accept cfg: the syntax of the
// address and the timeouts, with zero timeouts taking their defaults. It
// neither resolves nor connects. Errors wrap ErrConfig.
func (cfg Config) Validate() error {
	return cfg.withDefaults().validate()
}

// validate checks a configuration whose defaults have been applied.
func (cfg Config) validate() error {
	if err := validateAddress(cfg.Address); err != nil {
		return err
	}
	if err := validateTimeout("dial timeout", cfg.DialTimeout); err != nil {
		return err
	}
	return validateTimeout("response timeout", cfg.ResponseTimeout)
}

func validateTimeout(name string, d time.Duration) error {
	if d < MinTimeout || d > MaxTimeout {
		return fmt.Errorf("client: %w: %s %v is outside %v..%v", ErrConfig, name, d, MinTimeout, MaxTimeout)
	}
	return nil
}

// validateAddress checks the syntax of a "host:port" endpoint without
// resolving it. The port must be numeric, so no service database is
// consulted and "0" (any port) is refused.
func validateAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("client: %w: address %q: %w", ErrConfig, address, err)
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return fmt.Errorf("client: %w: address %q: port must be a number 1..65535", ErrConfig, address)
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	if !isHostName(host) {
		return fmt.Errorf("client: %w: address %q: %q is neither an IP address nor a host name", ErrConfig, address, host)
	}
	return nil
}

// isHostName reports whether s is a syntactically valid DNS host name: at
// most 253 characters of labels with 1–63 letters, digits and hyphens that
// neither start nor end with a hyphen, optionally followed by a final dot
// (RFC 1123 §2.1). Underscores are allowed as well, since they appear in
// names on local networks.
func isHostName(s string) bool {
	if len(s) > 0 && s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	label := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '.':
			if label == 0 || s[i-1] == '-' {
				return false
			}
			label = 0
			continue
		case c == '-':
			if label == 0 {
				return false
			}
		case c == '_', '0' <= c && c <= '9', 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		default:
			return false
		}
		label++
		if label > 63 {
			return false
		}
	}
	return s[len(s)-1] != '-'
}
