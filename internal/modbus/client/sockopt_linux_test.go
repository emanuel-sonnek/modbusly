package client

import (
	"syscall"
	"testing"
)

// TestConnect_setsKeepAlivePeriod checks that the explicit keep-alive
// period reaches the socket (Linux option names).
func TestConnect_setsKeepAlivePeriod(t *testing.T) {
	c, _ := connected(t, 0)
	for _, o := range []struct {
		name string
		opt  int
		want int
	}{
		{"TCP_KEEPIDLE", syscall.TCP_KEEPIDLE, 30},
		{"TCP_KEEPINTVL", syscall.TCP_KEEPINTVL, 10},
		{"TCP_KEEPCNT", syscall.TCP_KEEPCNT, 3},
	} {
		if v := sockopt(t, c, syscall.IPPROTO_TCP, o.opt); v != o.want {
			t.Errorf("%s = %d, want %d", o.name, v, o.want)
		}
	}
}
