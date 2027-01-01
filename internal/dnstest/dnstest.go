// Package dnstest answers name lookups in tests.
package dnstest

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
)

// Answer makes every name resolve to what answer returns, through a small DNS
// server. It is asked anew for each lookup. Names end in a dot, so that no search domain is added.
func Answer(t *testing.T, answer func() []string) {
	t.Helper()
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 1500)
		for {
			n, from, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			end := 12
			for end < n && b[end] != 0 {
				end += int(b[end]) + 1
			}
			end += 5 // the last zero, the type and the class
			if end > n {
				continue
			}
			kind := binary.BigEndian.Uint16(b[end-4:])
			reply := append([]byte{b[0], b[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, b[12:end]...)
			for _, a := range answer() {
				ip := netip.MustParseAddr(a)
				if ip.Is4() != (kind == 1) || kind != 1 && kind != 28 {
					continue
				}
				reply[7]++
				raw := ip.AsSlice()
				reply = append(reply, 0xc0, 12, 0, byte(kind), 0, 1, 0, 0, 0, 0, 0, byte(len(raw)))
				reply = append(reply, raw...)
			}
			c.WriteTo(reply, from)
		}
	}()
	old := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("udp4", c.LocalAddr().String())
	}}
	t.Cleanup(func() { net.DefaultResolver = old; c.Close() })
}
