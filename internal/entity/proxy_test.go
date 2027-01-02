package entity

import (
	"fmt"
	"testing"
)

func TestParseProxies(t *testing.T) {
	for list, want := range map[string]string{
		"":                          "[]",
		"192.0.2.10":                "[192.0.2.10/32]",
		" 192.0.2.10 , 2001:db8::1": "[192.0.2.10/32 2001:db8::1/128]",
		"198.51.100.7/24":           "[198.51.100.0/24]",
		"2001:db8:1::/48":           "[2001:db8:1::/48]",
		"::ffff:192.0.2.10":         "[192.0.2.10/32]",
		"::ffff:192.0.2.0/120":      "[192.0.2.0/24]",
	} {
		got, err := ParseProxies(list)
		if err != nil || fmt.Sprint(got) != want {
			t.Errorf("%q: got %v %v, want %s", list, got, err, want)
		}
	}
	for _, list := range []string{
		"proxy.example", "192.0.2.10:443", "192.0.2.10/33", "192.0.2.300", " ", "192.0.2.10,", "192.0.2.10 192.0.2.11",
		"fe80::1%eth0", "0.0.0.0/0", "::/0", "::ffff:0.0.0.0/96", "::ffff:192.0.2.0/64", "192.0.2.10,nonsense",
	} {
		if got, err := ParseProxies(list); err == nil {
			t.Errorf("%q: accepted as %v", list, got)
		}
	}
}

func TestClientAddress(t *testing.T) {
	trusted, err := ParseProxies("192.0.2.10,192.0.2.64/28,2001:db8:ff::1")
	if err != nil {
		t.Fatal(err)
	}
	const proxy = "192.0.2.10"
	for _, c := range []struct {
		why, peer string
		forwarded []string
		want      string
	}{
		{"untrusted peer", "198.51.100.1", []string{"203.0.113.5"}, "198.51.100.1"},
		{"trusted peer", proxy, []string{"203.0.113.5"}, "203.0.113.5"},
		{"spoofed left entry", proxy, []string{"198.51.100.99, 203.0.113.5"}, "203.0.113.5"},
		{"client names the proxy", proxy, []string{"192.0.2.10, 203.0.113.5"}, "203.0.113.5"},
		{"several proxies", proxy, []string{"198.51.100.99, 203.0.113.5, 192.0.2.70, 192.0.2.65"}, "203.0.113.5"},
		{"several header lines", proxy, []string{"198.51.100.99", "203.0.113.5", "192.0.2.70"}, "203.0.113.5"},
		{"client's own header line", proxy, []string{"198.51.100.99", "203.0.113.5"}, "203.0.113.5"},
		{"spaces and tabs", proxy, []string{" \t203.0.113.5  "}, "203.0.113.5"},
		{"IPv4 with port", proxy, []string{"203.0.113.5:5123"}, "203.0.113.5"},
		{"IPv6", "2001:db8:ff::1", []string{"2001:db8::5"}, "2001:db8::5"},
		{"IPv6 written long", proxy, []string{"2001:0DB8:0000::0005"}, "2001:db8::5"},
		{"IPv6 in brackets", proxy, []string{"[2001:db8::5]"}, "2001:db8::5"},
		{"IPv6 with port", proxy, []string{"[2001:db8::5]:5123"}, "2001:db8::5"},
		{"mapped client", proxy, []string{"::ffff:203.0.113.5"}, "203.0.113.5"},
		{"mapped peer", "::ffff:192.0.2.10", []string{"203.0.113.5"}, "203.0.113.5"},
		{"mapped proxy in the chain", proxy, []string{"203.0.113.5, ::ffff:192.0.2.70"}, "203.0.113.5"},
		{"no header", proxy, nil, proxy},
		{"empty header", proxy, []string{""}, proxy},
		{"empty last entry", proxy, []string{"203.0.113.5,"}, proxy},
		{"empty last line", proxy, []string{"203.0.113.5", ""}, proxy},
		{"garbage", proxy, []string{"unknown"}, proxy},
		{"garbage right of an address", proxy, []string{"203.0.113.5, unknown"}, proxy},
		{"garbage behind a proxy", proxy, []string{"203.0.113.5, unknown, 192.0.2.70"}, proxy},
		{"garbage left of the client", proxy, []string{"unknown, 203.0.113.5"}, "203.0.113.5"},
		{"only proxies", proxy, []string{"192.0.2.70, 192.0.2.65"}, proxy},
		{"zone", proxy, []string{"fe80::1%made-up"}, proxy},
		{"unspecified", proxy, []string{"0.0.0.0"}, proxy},
		{"bracketed IPv4", proxy, []string{"[203.0.113.5]"}, proxy},
		{"unreadable peer", "@", []string{"203.0.113.5"}, "@"},
	} {
		if got := ClientAddress(c.peer, c.forwarded, trusted); got != c.want {
			t.Errorf("%s: got %q, want %q", c.why, got, c.want)
		}
	}
	if got := ClientAddress(proxy, []string{"203.0.113.5"}, nil); got != proxy {
		t.Errorf("unset: got %q", got)
	}
}
