// Package publichttp fetches addresses that users enter. It only connects to
// the public internet, so that nobody can use a server to reach the services of
// its own machine or network.
package publichttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

// ErrNotPublic is the reason for a refused connection.
var ErrNotPublic = errors.New("not a public address")

// NewClient returns a client that refuses addresses that are not public. The
// timeout covers a whole request, including reading the response.
func NewClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // a proxy would connect to any address for us
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: RefusePrivate}
	transport.DialContext = dialer.DialContext
	return &http.Client{Transport: transport, Timeout: timeout}
}

// RefusePrivate is a net.Dialer's Control function that stops connections to
// addresses that are not public. It sees the address that a name resolved to,
// for redirects as well, so a name cannot hide a private address.
//
// It lists the machine's addresses through a netlink socket: a systemd unit with
// RestrictAddressFamilies has to allow AF_NETLINK, or every connection fails.
func RefusePrivate(_, address string, _ syscall.RawConn) error {
	interfaces, err := net.InterfaceAddrs()
	if err != nil {
		return fmt.Errorf("listing the machine's addresses: %w", err)
	}
	var own []netip.Addr
	for _, i := range interfaces {
		if prefix, err := netip.ParsePrefix(i.String()); err == nil {
			own = append(own, prefix.Addr())
		}
	}
	return check(address, own)
}

// check tells whether a connection to address is allowed from a machine that
// has the own addresses.
func check(address string, own []netip.Addr) error {
	target, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := target.Addr().Unmap()
	if !public(ip) {
		return fmt.Errorf("%s is %w", ip, ErrNotPublic)
	}
	// A firewall doesn't filter what the machine sends to itself, so only its
	// web server is as public as it is for everybody else.
	if slices.Contains(own, ip) && target.Port() != 80 && target.Port() != 443 {
		return fmt.Errorf("%s is %w of this machine", target, ErrNotPublic)
	}
	return nil
}

func public(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	if ip.Is6() && !publicIPv6.Contains(ip) {
		return false
	}
	return !slices.ContainsFunc(special, func(prefix netip.Prefix) bool { return prefix.Contains(ip) })
}

// Public IPv6 addresses are all assigned from this block.
var publicIPv6 = netip.MustParsePrefix("2000::/3")

// Blocks for special purposes that netip doesn't tell apart, from
// https://www.iana.org/assignments/iana-ipv4-special-registry and
// https://www.iana.org/assignments/iana-ipv6-special-registry.
var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // this network
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT and VPNs
	netip.MustParsePrefix("192.0.0.0/24"),  // protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarks
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved
	netip.MustParsePrefix("2001::/23"),     // protocol assignments, such as Teredo tunnels
	netip.MustParsePrefix("2002::/16"),     // 6to4, which contains an IPv4 address
}
