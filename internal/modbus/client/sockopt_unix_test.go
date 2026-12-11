//go:build unix

package client

import (
	"net"
	"syscall"
	"testing"
)

// sockopt reads an integer socket option of the client's TCP connection.
func sockopt(t *testing.T, c *Client, level, opt int) int {
	t.Helper()
	tcp, ok := c.link.conn.(*net.TCPConn)
	if !ok {
		t.Fatalf("connection is %T, want *net.TCPConn", c.link.conn)
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		t.Fatalf("SyscallConn: %v", err)
	}
	var v int
	var serr error
	if err := raw.Control(func(fd uintptr) { v, serr = syscall.GetsockoptInt(int(fd), level, opt) }); err != nil {
		t.Fatalf("Control: %v", err)
	}
	if serr != nil {
		t.Fatalf("getsockopt(%d, %d): %v", level, opt, serr)
	}
	return v
}

// TestConnect_setsRecommendedSocketOptions checks the options of TCP
// §4.3.2 on the socket itself: TCP_NODELAY and SO_KEEPALIVE.
func TestConnect_setsRecommendedSocketOptions(t *testing.T) {
	c, _ := connected(t, 0)
	if v := sockopt(t, c, syscall.IPPROTO_TCP, syscall.TCP_NODELAY); v == 0 {
		t.Error("TCP_NODELAY is off")
	}
	if v := sockopt(t, c, syscall.SOL_SOCKET, syscall.SO_KEEPALIVE); v == 0 {
		t.Error("SO_KEEPALIVE is off")
	}
}
