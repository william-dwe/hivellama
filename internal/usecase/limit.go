package usecase

import (
	"maps"
	"net/netip"
	"time"
)

const (
	// maxSources bounds each map of limits, to a few MB.
	maxSources = 10_000
	// sharedSource counts together the addresses that a full map has no room for.
	sharedSource = ""
)

// limitKey is what the limits count source as. One client usually holds a whole
// public IPv6 /64. Private addresses, such as Tailscale's, can share one between
// devices, so they stay apart.
func limitKey(source string) string {
	a, err := netip.ParseAddr(source)
	if err != nil || !a.Is6() || a.Is4In6() || a.Zone() != "" || a.IsPrivate() || !a.IsGlobalUnicast() {
		return source
	}
	return netip.PrefixFrom(a, 64).Masked().String()
}

// window returns the entry of m that counts source, and its count in the current
// window. Expired entries are swept before a new one is let in. A full map drops
// none that still counts: new addresses share one entry instead.
func window(m map[string]failures, source string, now time.Time) (string, failures) {
	expired := func(f failures) bool { return now.Sub(f.since) >= failureWindow }
	slot := limitKey(source)
	if _, ok := m[slot]; !ok {
		maps.DeleteFunc(m, func(_ string, f failures) bool { return expired(f) })
		if len(m) >= maxSources {
			slot = sharedSource
		}
	}
	f := m[slot]
	if expired(f) {
		f = failures{since: now}
	}
	return slot, f
}
