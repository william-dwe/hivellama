package entity

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// ParseProxies reads the trusted reverse proxies: IP addresses or CIDR ranges,
// separated by commas. "" trusts none.
func ParseProxies(list string) ([]netip.Prefix, error) {
	if list == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		p, err := netip.ParsePrefix(item)
		if err != nil {
			a, err := netip.ParseAddr(item)
			if err != nil || a.Zone() != "" {
				return nil, fmt.Errorf("%q is not an IP address or CIDR range", item)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		// Addresses are compared unmapped, so a mapped range is turned into IPv4.
		if a := p.Addr(); a.Is4In6() {
			if p.Bits() < 96 {
				return nil, fmt.Errorf("%q: write an IPv4 range as IPv4", item)
			}
			p = netip.PrefixFrom(a.Unmap(), p.Bits()-96)
		}
		if p.Bits() == 0 {
			return nil, fmt.Errorf("%q would let every client choose its own address", item)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// ClientAddress is peer, unless peer is a trusted proxy: then it is the
// rightmost address in forwarded, the X-Forwarded-For lines, that is not one
// too. Each proxy adds on the right, so a client can only write further left.
// Anything unreadable on the way there gives peer.
func ClientAddress(peer string, forwarded []string, trusted []netip.Prefix) string {
	isProxy := func(a netip.Addr) bool {
		return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	direct, err := netip.ParseAddr(peer)
	if err != nil || !isProxy(direct.Unmap().WithZone("")) {
		return peer
	}
	entries := strings.Split(strings.Join(forwarded, ","), ",")
	for _, entry := range slices.Backward(entries) {
		a, ok := forwardedAddr(strings.TrimSpace(entry))
		if !ok {
			return peer
		}
		if !isProxy(a) {
			return a.String()
		}
	}
	return peer
}

// forwardedAddr reads one X-Forwarded-For entry: an address, which may carry a
// port, with brackets around IPv6. A zone is the sender's free text, so refused.
func forwardedAddr(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	if err != nil {
		if ap, e := netip.ParseAddrPort(s); e == nil {
			a, err = ap.Addr(), nil
		} else if inner, found := strings.CutPrefix(s, "["); found && strings.HasSuffix(inner, "]") {
			if a, err = netip.ParseAddr(strings.TrimSuffix(inner, "]")); err == nil && !a.Is6() {
				return a, false
			}
		}
	}
	if err != nil || a.Zone() != "" || a.Unmap().IsUnspecified() {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}
