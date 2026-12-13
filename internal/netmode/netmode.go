// Package netmode decides whether a visitor is on the LAN or coming in
// from outside (WAN / Tailscale), which drives which card URL is used.
//
// MVP has no reverse proxy in front, so the TCP peer address is trusted
// directly and X-Forwarded-For is deliberately ignored.
package netmode

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

const (
	LAN = "lan"
	WAN = "wan"
)

var (
	// Tailscale assigns addresses from the CGNAT range; per product
	// decision that counts as WAN so wanUrl (tailnet name) is used.
	tailscaleNet = netip.MustParsePrefix("100.64.0.0/10")
	lanNets      = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("fc00::/7"),  // IPv6 unique local
		netip.MustParsePrefix("fe80::/10"), // IPv6 link local
	}
)

// ParseCIDRs parses the comma-separated lanCidrs setting. Bare IPs are
// accepted and treated as /32 (or /128). Empty input yields no prefixes.
func ParseCIDRs(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			out = append(out, p.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(part); err == nil {
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		return nil, fmt.Errorf("invalid CIDR %q", part)
	}
	return out, nil
}

// Detect classifies a client IP. Custom LAN CIDRs win first (so a user
// may reclassify their tailnet range as LAN), then Tailscale is WAN,
// then RFC1918/loopback/ULA is LAN, everything else is WAN.
func Detect(ip netip.Addr, custom []netip.Prefix) string {
	ip = ip.Unmap()
	for _, p := range custom {
		if p.Contains(ip) {
			return LAN
		}
	}
	if tailscaleNet.Contains(ip) {
		return WAN
	}
	for _, p := range lanNets {
		if p.Contains(ip) {
			return LAN
		}
	}
	return WAN
}

// ClientIP extracts the IP from an http.Request RemoteAddr ("ip:port").
func ClientIP(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}
