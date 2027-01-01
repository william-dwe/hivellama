package repository

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/william-dwe/hivellama/internal/entity"
)

// names makes every name resolve to what answer returns, through a small DNS
// server. Names end in a dot, so that no search domain is added.
func names(t *testing.T, answer func() []string) {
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

func port(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

// hubOn is a hub repository that takes loopback for the tailnet and trusts ca.
func hubOn(base string, ca *x509.Certificate) *HubRepositoryImpl {
	r := NewHubRepository(base, "secret", func(ip netip.Addr) bool { return ip == netip.MustParseAddr("127.0.0.1") })
	if ca != nil {
		roots := x509.NewCertPool()
		roots.AddCert(ca)
		r.client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	return r
}

func checkin(r *HubRepositoryImpl) error {
	_, err := r.Checkin(context.Background(), entity.Report{})
	return err
}

func TestHubAddressIsCheckedOnEveryConnection(t *testing.T) {
	var hits atomic.Int32
	count := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Connection", "close")
		w.Write([]byte("{}"))
	})
	plain, secure := httptest.NewServer(count), httptest.NewTLSServer(count)
	defer plain.Close()
	defer secure.Close()

	// The real rule: nothing but a Tailscale address, whatever the URL says.
	for _, base := range []string{plain.URL, secure.URL, "http://localhost:" + port(t, plain.URL),
		"http://[::ffff:127.0.0.1]:" + port(t, plain.URL), "http://2130706433:" + port(t, plain.URL)} {
		if err := checkin(NewHubRepository(base, "secret", entity.IsTailnet)); err == nil {
			t.Errorf("connected to %s", base)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests reached an address outside the tailnet", n)
	}

	// A name that later points elsewhere. 127.0.0.2 reaches this machine too.
	elsewhere, err := net.Listen("tcp4", "127.0.0.2:"+port(t, plain.URL))
	if err != nil {
		t.Skip("needs 127.0.0.2: ", err)
	}
	var stolen atomic.Int32
	other := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen.Add(1) })}
	go other.Serve(elsewhere)
	defer other.Close()
	var now atomic.Value
	now.Store([]string{"127.0.0.1"})
	names(t, func() []string { return now.Load().([]string) })
	r := hubOn("http://hub.test.:"+port(t, plain.URL), nil)
	if err := checkin(r); err != nil || hits.Load() != 1 {
		t.Fatalf("%v, %d requests", err, hits.Load())
	}
	now.Store([]string{"127.0.0.2"})
	if err := checkin(r); err == nil || !strings.Contains(err.Error(), "not a Tailscale address") {
		t.Errorf("followed the name elsewhere: %v", err)
	}
	// Of several addresses, only the right one gets a connection.
	now.Store([]string{"127.0.0.2", "::1", "127.0.0.1"})
	if err := checkin(r); err != nil || hits.Load() != 2 {
		t.Errorf("several addresses: %v, %d requests", err, hits.Load())
	}
	now.Store([]string{"::1"})
	if err := checkin(r); err == nil {
		t.Error("connected over IPv6")
	}
	if n := stolen.Load(); n != 0 {
		t.Errorf("%d requests went to another address", n)
	}
}

func TestHubCertificateIsAlwaysChecked(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hive/checkin" {
			w.Write([]byte("{}"))
			return
		}
		w.WriteHeader(401)
	}))
	defer s.Close()
	good := hubOn(s.URL, s.Certificate())
	if err := checkin(good); err != nil {
		t.Error("trusted certificate:", err)
	}
	if err := good.Reach(t.Context()); err != nil {
		t.Error("reach:", err)
	}
	if err := checkin(hubOn(s.URL, nil)); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("unknown authority: %v", err)
	}
	// The test certificate is for example.com and 127.0.0.1, not for this name.
	names(t, func() []string { return []string{"127.0.0.1"} })
	if err := checkin(hubOn("https://hub.test.:"+port(t, s.URL), s.Certificate())); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("certificate of another name: %v", err)
	}
	if err := checkin(hubOn("https://example.com.:"+port(t, s.URL), s.Certificate())); err != nil {
		t.Errorf("certificate of this name: %v", err)
	}
}

func TestHubKeyGoesNowhereElse(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer other.Close()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, other.URL)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	names(t, func() []string { return []string{"127.0.0.1"} }) // Go never uses a proxy for an IP of this machine
	hub := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer hub.Close()
	r := hubOn("https://example.com.:"+port(t, hub.URL), hub.Certificate())
	// Go reads the environment only once, so an earlier test may hide a proxy below.
	if r.client.Transport.(*http.Transport).Proxy != nil {
		t.Error("may use a proxy")
	}
	if err := checkin(r); err == nil || !strings.Contains(err.Error(), "307") {
		t.Errorf("redirect: %v", err)
	}
	if err := r.Reach(t.Context()); err == nil {
		t.Error("a redirect passes for a hub")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests went to a proxy or another host", n)
	}
}
