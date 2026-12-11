package client

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNew_address(t *testing.T) {
	tests := []struct {
		address string
		valid   bool
	}{
		{"192.168.0.10:502", true},
		{"127.0.0.1:1", true},
		{"10.0.0.1:65535", true},
		{"[::1]:502", true},
		{"[fe80::1%eth0]:502", true},
		{"plc-01.example.com:502", true},
		{"plc_01:502", true},
		{"localhost.:502", true},
		{strings.Repeat("a", 63) + ".example:502", true},
		{"", false},
		{"192.168.0.10", false},
		{"192.168.0.10:", false},
		{":502", false},
		{"192.168.0.10:0", false},
		{"192.168.0.10:65536", false},
		{"192.168.0.10:-1", false},
		{"192.168.0.10:modbus", false},
		{"::1:502", false},
		{"plc 01:502", false},
		{"-plc:502", false},
		{"plc-:502", false},
		{"plc..example:502", false},
		{".plc:502", false},
		{"plc/1:502", false},
		{strings.Repeat("a", 64) + ".example:502", false},
		{strings.Repeat("a.", 126) + "ab:502", false}, // 254 characters
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			_, err := New(Config{Address: tt.address})
			if tt.valid && err != nil {
				t.Errorf("New(%q) error = %v, want nil", tt.address, err)
			}
			if !tt.valid && !errors.Is(err, ErrConfig) {
				t.Errorf("New(%q) error = %v, want ErrConfig", tt.address, err)
			}
		})
	}
}

func Test_isHostName_lengthLimit(t *testing.T) {
	name := strings.Repeat("a.", 126) + "a" // 253 characters
	if !isHostName(name) || !isHostName(name+".") {
		t.Errorf("isHostName rejects a name of 253 characters")
	}
	if isHostName(name + "a") {
		t.Errorf("isHostName accepts a name of 254 characters")
	}
}

func TestNew_timeouts(t *testing.T) {
	t.Run("zero timeouts take the defaults", func(t *testing.T) {
		c, err := New(Config{Address: "127.0.0.1:502"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := c.Config(); got.DialTimeout != 3*time.Second || got.ResponseTimeout != 2*time.Second {
			t.Errorf("timeouts = %v, %v, want 3s, 2s", got.DialTimeout, got.ResponseTimeout)
		}
	})

	tests := []struct {
		timeout time.Duration
		valid   bool
	}{
		{100 * time.Millisecond, true},
		{60 * time.Second, true},
		{100*time.Millisecond - 1, false},
		{60*time.Second + 1, false},
		{-time.Second, false},
	}
	for _, tt := range tests {
		for _, field := range []string{"dial", "response"} {
			cfg := Config{Address: "127.0.0.1:502"}
			if field == "dial" {
				cfg.DialTimeout = tt.timeout
			} else {
				cfg.ResponseTimeout = tt.timeout
			}
			c, err := New(cfg)
			switch {
			case tt.valid && err != nil:
				t.Errorf("%s timeout %v: error = %v, want nil", field, tt.timeout, err)
			case tt.valid && c.Config() != cfg.withDefaults():
				t.Errorf("%s timeout %v: Config() = %+v, want %+v", field, tt.timeout, c.Config(), cfg.withDefaults())
			case !tt.valid && !errors.Is(err, ErrConfig):
				t.Errorf("%s timeout %v: error = %v, want ErrConfig", field, tt.timeout, err)
			}
		}
	}
}

func TestNew_unitIDIsKeptAsGiven(t *testing.T) {
	for _, id := range []uint8{0, 1, 247, DefaultUnitID} {
		c, err := New(Config{Address: "127.0.0.1:502", UnitID: id})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := c.Config().UnitID; got != id {
			t.Errorf("UnitID = %d, want %d", got, id)
		}
	}
}

func Test_newDialer_enablesKeepAliveWithExplicitPeriod(t *testing.T) {
	d := newDialer()
	ka := d.KeepAliveConfig
	if !ka.Enable || ka.Idle != 30*time.Second || ka.Interval != 10*time.Second || ka.Count != 3 {
		t.Errorf("KeepAliveConfig = %+v, want enabled with 30s idle, 10s interval, 3 probes (TCP §4.3.2)", ka)
	}
	if d.Timeout != 0 || !d.Deadline.IsZero() {
		t.Errorf("dialer has its own time limit; the dial timeout must come from the context alone")
	}
}

func TestConfig_Validate(t *testing.T) {
	tests := []struct {
		name  string
		cfg   Config
		valid bool
	}{
		{"defaults for the timeouts", Config{Address: "192.0.2.1:502"}, true},
		{"the timeout limits", Config{Address: "plc:502", DialTimeout: MinTimeout, ResponseTimeout: MaxTimeout}, true},
		{"an invalid host", Config{Address: "plc 1:502"}, false},
		{"a dial timeout below the minimum", Config{Address: "plc:502", DialTimeout: MinTimeout - 1}, false},
		{"a response timeout above the maximum", Config{Address: "plc:502", ResponseTimeout: MaxTimeout + 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			_, newErr := New(tt.cfg)
			if (err == nil) != tt.valid || (newErr == nil) != tt.valid {
				t.Errorf("Validate() = %v, New error = %v; want valid = %v from both", err, newErr, tt.valid)
			}
			if !tt.valid && !errors.Is(err, ErrConfig) {
				t.Errorf("Validate() = %v, want ErrConfig", err)
			}
		})
	}
}
