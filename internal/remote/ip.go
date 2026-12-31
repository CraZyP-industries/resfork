package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

// ErrPrivateIP is returned when a connection targets a loopback, private,
// link-local, unique-local, CGNAT, multicast, or unspecified address and
// AllowPrivate is false.
var ErrPrivateIP = errors.New("refusing to connect to a private or local network address")

var cgnatNet = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// IsBlockedIP reports whether ip is a loopback, RFC1918 private, link-local,
// unique-local, CGNAT, multicast, or unspecified address.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if len(ip) == net.IPv4len && cgnatNet.Contains(ip) {
		return true
	}
	return false
}

// DialContext dials network/address with the given timeout and rejects
// private/local IPs unless allowPrivate is true.
func DialContext(ctx context.Context, network, address string, timeout time.Duration, allowPrivate bool) (net.Conn, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	d := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
		Control: func(netw, addr string, c syscall.RawConn) error {
			if allowPrivate {
				return nil
			}
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return fmt.Errorf("%w: bad address %q", ErrPrivateIP, addr)
			}
			ip := net.ParseIP(host)
			if IsBlockedIP(ip) {
				return fmt.Errorf("%w: %s", ErrPrivateIP, host)
			}
			return nil
		},
	}
	return d.DialContext(ctx, network, address)
}
