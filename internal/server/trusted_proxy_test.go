package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/william-dwe/hivellama/internal/entity"
)

// behind calls the hub from 127.0.0.1 with one X-Forwarded-For line for each of forwarded.
func (r *adminRig) behind(method, path, key, body string, forwarded ...string) (int, *http.Response) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.url+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hive", "1")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for _, f := range forwarded {
		req.Header.Add("X-Forwarded-For", f)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { res.Body.Close() })
	return res.StatusCode, res
}

func rigTrusting(t *testing.T, list string) *adminRig {
	t.Helper()
	trusted, err := entity.ParseProxies(list)
	if err != nil {
		t.Fatal(err)
	}
	return newAdminRig(t, trusted...)
}

// askedFrom is "Asked from" of a join request sent with forwarded.
func (r *adminRig) askedFrom(forwarded ...string) string {
	r.t.Helper()
	status, res := r.behind("POST", "/hive/join", "", `{"name":"beta"}`, forwarded...)
	var asked struct{ Code string }
	if json.NewDecoder(res.Body).Decode(&asked); status != 201 {
		r.t.Fatalf("join: %d", status)
	}
	var j entity.PendingWorker
	json.Unmarshal([]byte(r.want(200, "", "GET", "/joins/"+asked.Code, r.admin, "", "")), &j)
	return j.Address
}

func TestTrustedProxyAskedFrom(t *testing.T) {
	for _, c := range []struct {
		why, list, want string
		forwarded       []string
	}{
		{"unset", "", "127.0.0.1", []string{"203.0.113.5"}},
		{"untrusted peer", "192.0.2.10", "127.0.0.1", []string{"203.0.113.5"}},
		{"trusted peer", "127.0.0.1", "203.0.113.5", []string{"203.0.113.5"}},
		{"spoofed left entry", "127.0.0.1", "203.0.113.5", []string{"198.51.100.99", "203.0.113.5"}},
		{"garbage", "127.0.0.1", "127.0.0.1", []string{"unknown"}},
		{"IPv6", "127.0.0.0/8", "2001:db8::5", []string{"2001:db8::5"}},
	} {
		if got := rigTrusting(t, c.list).askedFrom(c.forwarded...); got != c.want {
			t.Errorf("%s: asked from %q, want %q", c.why, got, c.want)
		}
	}
}

// The three limits: join requests, sign-ins and wrong keys.
func TestTrustedProxyLimits(t *testing.T) {
	const login, overview = "/hive/api/v1/login", "/hive/api/v1/overview"
	for _, limit := range []struct {
		name         string
		times        int
		method, path string
		key, body    string
		before       int
	}{
		{"join", 5, "POST", "/hive/join", "", `{"name":"beta"}`, 201},
		{"sign-in", 10, "POST", login, "", `{"password":"wrong password"}`, 401},
		{"wrong key", 10, "GET", overview, "wrong", "", 401},
	} {
		for _, c := range []struct {
			why, list string
			other     int // what a second client gets once the first is blocked
		}{
			{"unset", "", 429},
			{"untrusted peer", "192.0.2.10", 429},
			{"trusted peer", "127.0.0.1", limit.before},
		} {
			r := rigTrusting(t, c.list)
			call := func(forwarded ...string) int {
				status, _ := r.behind(limit.method, limit.path, limit.key, limit.body, forwarded...)
				return status
			}
			for range limit.times {
				if got := call("203.0.113.5"); got != limit.before {
					t.Fatalf("%s, %s: got %d before the limit", limit.name, c.why, got)
				}
			}
			if got := call("203.0.113.6"); got != c.other {
				t.Errorf("%s, %s: a second client got %d, want %d", limit.name, c.why, got, c.other)
			}
			// A new left entry is not a new client.
			if got := call("198.51.100.99, 203.0.113.5"); got != 429 {
				t.Errorf("%s, %s: a spoofed entry got %d, want 429", limit.name, c.why, got)
			}
			if got := call("198.51.100.99", "203.0.113.5"); got != 429 {
				t.Errorf("%s, %s: a spoofed line got %d, want 429", limit.name, c.why, got)
			}
		}
	}
}

// A bad list stops the hub before it listens or writes anything.
func TestHubRefusesBadTrustedProxies(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // so that a hub that does start stops at once
	err := RunHub(ctx, HubOptions{ConfigPath: filepath.Join(dir, "hive.yaml"), KeysPath: filepath.Join(dir, "keys.json"),
		Listen: "127.0.0.1:0", InContainer: true, TrustedProxies: "192.0.2.10,proxy.example"})
	if err == nil || !strings.Contains(err.Error(), "HIVE_TRUSTED_PROXIES") || !strings.Contains(err.Error(), `"proxy.example"`) {
		t.Errorf("got %v", err)
	}
}

// A public IPv6 /64 is one client to the limits, and no other address is grouped.
func TestTrustedProxyIPv6Limits(t *testing.T) {
	for _, c := range []struct {
		why, first, second string
		other              int
	}{
		{"same public /64", "2001:db8:1:2::1", "2001:db8:1:2:aaaa::2", 429},
		{"another public /64", "2001:db8:1:2::1", "2001:db8:1:3::1", 401},
		{"private IPv6", "fd00:db8:1:2::1", "fd00:db8:1:2::2", 401},
		{"IPv4", "203.0.113.5", "203.0.113.6", 401},
	} {
		r := rigTrusting(t, "127.0.0.1")
		call := func(from string) int {
			status, _ := r.behind("GET", "/hive/api/v1/overview", "wrong", "", from)
			return status
		}
		for range 10 {
			call(c.first)
		}
		if got := call(c.second); got != c.other {
			t.Errorf("%s: got %d, want %d", c.why, got, c.other)
		}
	}
}

// The start log says which proxies the hub trusts, also when there are none.
func TestHubLogsTrustedProxies(t *testing.T) {
	for list, want := range map[string]string{"": "proxies=[]", "192.0.2.7/24,2001:db8::1": `proxies="[192.0.2.0/24 2001:db8::1/128]"`} {
		dir := t.TempDir()
		seed := filepath.Join(dir, "hive.yaml")
		rewrite(t, seed, config)
		var out bytes.Buffer
		old, w, flags := slog.Default(), log.Writer(), log.Flags()
		slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := RunHub(ctx, HubOptions{ConfigPath: seed, KeysPath: filepath.Join(dir, "keys.json"),
			Listen: "127.0.0.1:0", InContainer: true, TrustedProxies: list})
		slog.SetDefault(old)
		log.SetOutput(w)
		log.SetFlags(flags)
		if err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("%q: %v, log %s", list, err, out.String())
		}
	}
}
