//go:build linux

package netcap

import (
	"fmt"
	"net"
	"syscall"
)

const soOriginalDst = 80 // linux/netfilter_ipv4.h

// originalDst returns the pre-REDIRECT destination of an accepted TCP conn,
// or "" when the conn was not redirected.
func originalDst(c net.Conn) string {
	tc, ok := c.(*net.TCPConn)
	if !ok {
		return ""
	}
	rc, err := tc.SyscallConn()
	if err != nil {
		return ""
	}
	var out string
	_ = rc.Control(func(fd uintptr) {
		// sockaddr_in is 16 bytes; IPv6Mreq is a convenient 20-byte buffer.
		m, err := syscall.GetsockoptIPv6Mreq(int(fd), syscall.IPPROTO_IP, soOriginalDst)
		if err != nil {
			return
		}
		b := m.Multiaddr
		port := int(b[2])<<8 | int(b[3])
		ip := net.IPv4(b[4], b[5], b[6], b[7])
		la, _ := c.LocalAddr().(*net.TCPAddr)
		if la != nil && la.IP.Equal(ip) && la.Port == port {
			return // not redirected
		}
		out = fmt.Sprintf("%s:%d", ip, port)
	})
	return out
}
