package assistant

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// lookupIP resolves a host for the dialer. It is a variable so a test can say
// what a name resolves to; production uses the system resolver.
var lookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// The ranges that count as local beyond what netip answers itself. They
// are kept here rather than imported from internal/config/egress.go because
// this package may not depend on config (purity_test.go), and the two lists
// guard different promises: that one refuses an address being saved, this
// one refuses bytes leaving. They are not the same list on purpose: the
// NAT64 and 6to4 ranges egress.go refuses are addresses that get translated
// to a public one on the way out, which is the opposite of local, so a
// local-only dialer is right to let them through to the public-address rule.
var localPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("fec0::/10"),
}

// IsLocalAddress says whether an address is this machine, its link-local
// neighbourhood or a private network: the places a local model lives, and
// the only places local-only mode lets a request go.
func IsLocalAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsPrivate() || ip.IsUnspecified() {
		return true
	}
	for _, p := range localPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// NewDialer returns the dial function the assistant's HTTP clients use. With
// localOnly set it resolves the host first and refuses to connect when any
// address the name resolves to is public, so the promise that a local model
// stays local is kept against the resolver's answer and not the name's look.
//
// With refuse set it also refuses any address refuse names a reason for. A
// provider's address is checked when it is saved, but only as written: a name
// is judged when it is dialled, or anyone who may save one could point it at a
// name that resolves to this machine or its network. proxied says whether an
// address is the egress proxy a request was sent through, which is where the
// operator chose to send it; the provider behind it is judged by CheckHost.
func NewDialer(localOnly bool, refuse func(netip.Addr) string, proxied func(address string) bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		check := refuse
		if check != nil && proxied != nil && proxied(address) {
			check = nil
		}
		if !localOnly && check == nil {
			return dialer.DialContext(ctx, network, address)
		}
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addrs, err := lookupIP(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			if localOnly && !IsLocalAddress(a) {
				return nil, fmt.Errorf("local-only mode refuses %s: it resolves to %s, which is not on this machine or a private network", host, a)
			}
			if check != nil {
				if why := check(a); why != "" {
					return nil, fmt.Errorf("%s resolves to %s, %s", host, a, why)
				}
			}
		}
		if len(addrs) == 0 {
			return nil, fmt.Errorf("refusing %s: it resolves to nothing", host)
		}
		// The addresses judged are the addresses dialled, so a second answer
		// from the resolver cannot swap in one that was never checked. Each is
		// tried in turn, as net.Dialer would, so a dual-stack provider with a
		// broken IPv6 route still answers on IPv4.
		var firstErr error
		for _, a := range addrs {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
			if firstErr == nil {
				firstErr = err
			}
			if ctx.Err() != nil {
				break
			}
		}
		return nil, firstErr
	}
}

// CheckHost refuses a host when any address it resolves to is one refuse
// names a reason for. It is the check for a request sent through a proxy,
// where the dialer only ever sees the proxy's address.
func CheckHost(ctx context.Context, host string, refuse func(netip.Addr) string) error {
	addrs, err := lookupIP(ctx, host)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if why := refuse(a); why != "" {
			return fmt.Errorf("%s resolves to %s, %s", host, a, why)
		}
	}
	return nil
}
