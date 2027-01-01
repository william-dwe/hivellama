package scripts_test

import (
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// joinHub is a hub that approves every request to join at once.
type joinHub struct {
	*httptest.Server
	mu    sync.Mutex
	old   bool // from before https hub URLs
	moved bool // redirects everything
	login bool // is not a hub: answers 401 to everything
	deny  bool // the admin rejects every request
	keys  int  // requests with a key
	seen  []string
}

func (h *joinHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, r.Method+" "+r.URL.Path)
	if h.moved {
		http.Redirect(w, r, "http://127.0.0.1:1/", http.StatusFound)
		return
	}
	if r.Header.Get("Authorization") != "" {
		h.keys++
	}
	if h.login {
		w.Header().Set("WWW-Authenticate", `Basic realm="proxy"`)
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/hive/join":
		w.WriteHeader(201)
		fmt.Fprint(w, `{"code":"AAAA-BBBB","token":"tok"}`)
	case "/hive/join/poll":
		if h.deny {
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"key":"new-key"}`)
	case "/hive/download/darwin-arm64":
		if !h.old {
			w.Header().Set("X-Hive-Worker-Https", "1")
		}
		if _, pass, _ := r.BasicAuth(); pass != "new-key" && pass != "good-key" {
			w.Header().Set("WWW-Authenticate", `Basic realm="hivellama"`)
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, newProgram)
	}
}

// joins is how often the hub was asked for a key. Each time replaces the one in use.
func (h *joinHub) joins() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Count(strings.Join(h.seen, "\n")+"\n", "POST /hive/join\n")
}

const (
	newProgram = "#!/bin/sh\n[ \"$2\" = check ] || echo \"started $*\"\n"
	oldProgram = "#!/bin/sh\n[ \"$2\" = check ] && { echo 'hive: usage:' >&2; exit 1; }\necho \"started $*\"\n"
	badProgram = "#!/bin/sh\n[ \"$2\" = check ] && { echo 'hive: x509: unknown authority' >&2; exit 1; }\necho \"started $*\"\n"
)

const outsideProgram = "#!/bin/sh\necho 'hive: hub hub.test is not a Tailscale address' >&2; exit 1\n"

// useProxies sets every way to send curl through a proxy that does not exist.
func useProxies(d *device, _ *joinHub) {
	d.write(".curlrc", "proxy = http://127.0.0.1:1\n", 0o600)
	for _, name := range []string{"http_proxy", "https_proxy", "HTTPS_PROXY", "ALL_PROXY"} {
		d.env = append(d.env, name+"=http://127.0.0.1:1")
	}
}

// device is a copy of ./hive with stand-ins for the system's programs.
type device struct {
	t      *testing.T
	dir    string
	env    []string
	system string
	typed  string // at the key prompt; "" is just Enter
	real   bool   // keep the real address rule; otherwise loopback is the tailnet
}

func (d *device) write(name, text string, mode os.FileMode) {
	d.t.Helper()
	path := filepath.Join(d.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		d.t.Fatal(err)
	}
}

func (d *device) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(d.dir, name))
	return strings.TrimSpace(string(b))
}

func (d *device) up(hub string) (string, error) {
	d.t.Helper()
	bash := os.Getenv("HIVE_TEST_BASH")
	if bash == "" {
		bash = "bash"
	}
	for _, need := range []string{bash, "curl"} {
		if _, err := exec.LookPath(need); err != nil {
			d.t.Skip("needs ", need)
		}
	}
	for _, name := range []string{"hive", "scripts/join_hive.sh", "scripts/fetch_worker.sh", "scripts/source_version.sh"} {
		b, err := os.ReadFile("../" + name)
		if err != nil {
			d.t.Fatal(err)
		}
		text := string(b)
		if name == "scripts/join_hive.sh" && !d.real {
			text = strings.Replace(text, "\nsay()", "\nTAILNET_RE='^127[.]0[.]0[.]1$'\nsay()", 1)
		}
		d.write(name, text, 0o700)
	}
	d.write("stand-ins/uname", "#!/bin/sh\n[ \"${1:-}\" = -m ] && echo arm64 || echo "+d.system+"\n", 0o700)
	d.write("stand-ins/tailscale", "#!/bin/sh\n[ \"$1\" = ip ] && echo 100.64.0.9 || true\n", 0o700)
	// The container's program is the one in container.
	d.write("stand-ins/docker", `#!/bin/sh
echo "$*" >> "$(dirname "$0")/../docker.log"
cat >/dev/null # takes what it is given, so the key prompt must come from elsewhere
case "$*" in *" worker check "*) exec "$(dirname "$0")/../container" worker check ;; esac
`, 0o700)
	cmd := exec.Command(bash, filepath.Join(d.dir, "hive"), "worker", "up", "--hub", hub, "--name", "demo")
	cmd.Env = append([]string{"PATH=" + filepath.Join(d.dir, "stand-ins") + ":" + os.Getenv("PATH"),
		"HOME=" + d.dir, "HIVE_HOME=" + filepath.Join(d.dir, "home"), "HIVE_JOIN_INTERVAL=0"}, d.env...)
	cmd.Stdin = strings.NewReader(d.typed + "\n")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func newJoin(t *testing.T, system string, secure bool) (*device, *joinHub) {
	h := &joinHub{}
	d := &device{t: t, dir: t.TempDir(), system: system}
	if secure {
		h.Server = httptest.NewTLSServer(h)
		d.write("ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: h.Certificate().Raw})), 0o600)
		d.env = []string{"CURL_CA_BUNDLE=" + filepath.Join(d.dir, "ca.pem")}
	} else {
		h.Server = httptest.NewServer(h)
	}
	t.Cleanup(h.Close)
	return d, h
}

func TestJoinOnAMac(t *testing.T) {
	for name, c := range map[string]struct {
		http    bool
		program string // in bin already
		saved   string // key
		change  func(*device, *joinHub)
		joins   int
		want    string // in the output
		fails   bool
	}{
		"https, no program yet":              {joins: 1, want: "started worker up"},
		"https, new program":                 {program: newProgram, joins: 1, want: "started worker up"},
		"https, saved key":                   {program: newProgram, saved: "good-key", want: "started worker up"},
		"https, refused key":                 {program: newProgram, saved: "bad-key", joins: 1, want: "started worker up"},
		"http, no program yet":               {http: true, joins: 1, want: "started worker up"},
		"http, old hub":                      {http: true, joins: 1, want: "started worker up", change: func(_ *device, h *joinHub) { h.old = true }},
		"http, old program":                  {http: true, program: oldProgram, joins: 1, want: "started worker up"},
		"https, old program":                 {program: oldProgram, want: "rm bin/hive-worker", fails: true},
		"https, old program, saved key":      {program: oldProgram, saved: "good-key", want: "rm bin/hive-worker", fails: true},
		"https, old program, refused key":    {program: oldProgram, saved: "bad-key", want: "rm bin/hive-worker", fails: true},
		"https, old hub":                     {want: "Update the hub", fails: true, change: func(_ *device, h *joinHub) { h.old = true }},
		"https, program refuses":             {program: badProgram, want: "unknown authority", fails: true},
		"https, program refuses, saved key":  {program: badProgram, saved: "bad-key", want: "started worker up"},
		"https, unknown authority":           {want: "certificate", fails: true, change: func(d *device, _ *joinHub) { d.env = nil }},
		"https, unknown authority, insecure": {want: "certificate", fails: true, change: func(d *device, _ *joinHub) { d.env = nil; d.write(".curlrc", "insecure\n", 0o600) }},
		"https, outside the tailnet":         {want: "must have a Tailscale address", fails: true, change: func(d *device, _ *joinHub) { d.real = true }},
		"http, outside the tailnet":          {http: true, want: "must have a Tailscale address", fails: true, change: func(d *device, _ *joinHub) { d.real = true }},
		"https, redirect":                    {want: "HTTP 302", fails: true, change: func(d *device, h *joinHub) { h.moved = true; d.write(".curlrc", "location\n", 0o600) }},
		"hub down":                           {want: "Cannot reach", fails: true, change: func(_ *device, h *joinHub) { h.Close() }},
		"hub down, saved key":                {program: newProgram, saved: "good-key", want: "started worker up", change: func(_ *device, h *joinHub) { h.Close() }},
		"proxies are not used":               {joins: 1, want: "started worker up", change: useProxies},
		"proxies are not used, refused key":  {program: newProgram, saved: "bad-key", joins: 1, want: "started worker up", change: useProxies},
		"not a hub":                          {want: "No hub answers", fails: true, change: func(_ *device, h *joinHub) { h.login = true }},
		"not a hub, saved key":               {program: newProgram, saved: "good-key", want: "started worker up", change: func(_ *device, h *joinHub) { h.login = true }},
		"refused key, request rejected":      {program: newProgram, saved: "bad-key", joins: 1, want: "rejected", fails: true, change: func(_ *device, h *joinHub) { h.deny = true }},
		"outside the tailnet, saved key":     {program: newProgram, saved: "good-key", want: "must have a Tailscale address", fails: true, change: func(d *device, _ *joinHub) { d.real = true }},
		"asked for a new key":                {program: newProgram, saved: "good-key", joins: 1, want: "started worker up", change: func(d *device, _ *joinHub) { d.env = append(d.env, "HIVE_NEW_KEY=1") }},
		"asked for a new key, rejected": {program: newProgram, saved: "good-key", joins: 1, want: "rejected", fails: true, change: func(d *device, h *joinHub) {
			h.deny, d.env = true, append(d.env, "HIVE_NEW_KEY=1")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, h := newJoin(t, "Darwin", !c.http)
			if c.program != "" {
				d.write("bin/hive-worker", c.program, 0o700)
			}
			if c.saved != "" {
				d.write("home/worker.key", c.saved, 0o600)
			}
			if c.change != nil {
				c.change(d, h)
			}
			out, err := d.up(h.URL)
			if (err != nil) != c.fails || !strings.Contains(out, c.want) || c.fails && strings.Contains(out, "started worker up") {
				t.Errorf("%v: %s", err, out)
			}
			if n := h.joins(); n != c.joins {
				t.Errorf("asked for a key %d times, not %d: %s", n, c.joins, out)
			}
			key := c.saved
			if c.joins > 0 && !c.fails {
				key = "new-key"
			}
			if got := d.read("home/worker.key"); got != key {
				t.Errorf("key %q, not %q", got, key)
			}
			if h.login && h.keys > 0 {
				t.Error("sent a key to something that is not a hub")
			}
			if d.read("worker.env") != "" && c.fails && c.joins == 0 {
				t.Error("saved a hub that cannot be used")
			}
		})
	}
}

// On Linux the program is in the image, which ./hive builds from its own source.
func TestJoinOnLinux(t *testing.T) {
	for name, c := range map[string]struct {
		program, saved, typed string
		joins                 int
		fails                 bool
		change                func(*device, *joinHub)
	}{
		"joins":                           {newProgram, "", "", 1, false, nil},
		"given a key":                     {newProgram, "", "good-key", 0, false, nil},
		"program refuses":                 {badProgram, "", "", 0, true, nil},
		"program refuses, old key":        {badProgram, "bad-key", "", 0, false, nil},
		"hub down, old key":               {newProgram, "good-key", "", 0, false, func(_ *device, h *joinHub) { h.Close() }},
		"not a hub, old key":              {newProgram, "good-key", "", 0, false, func(_ *device, h *joinHub) { h.login = true }},
		"outside, old key":                {newProgram, "good-key", "", 0, true, func(d *device, _ *joinHub) { d.real = true }},
		"outside and down, old key":       {newProgram, "good-key", "", 0, true, func(d *device, h *joinHub) { d.real = true; h.Close() }},
		"outside for the container":       {outsideProgram, "good-key", "", 0, true, nil},
		"down, outside for the container": {outsideProgram, "good-key", "", 0, true, func(_ *device, h *joinHub) { h.Close() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, h := newJoin(t, "Linux", true)
			d.typed = c.typed
			d.write("container", c.program, 0o700)
			if c.saved != "" {
				d.write("data/worker/worker.key", c.saved, 0o600)
			}
			if c.change != nil {
				c.change(d, h)
			}
			out, err := d.up(h.URL)
			log := d.read("docker.log")
			if c.fails && (d.read("worker.env") != "" || strings.Contains(log, " worker config ")) {
				t.Errorf("saved a hub that cannot be used:\n%s", log)
			}
			if key := d.read("data/worker/worker.key"); c.saved != "" && key != c.saved {
				t.Errorf("the saved key became %q", key)
			}
			if (err != nil) != c.fails || strings.HasSuffix(log, " up -d") == c.fails || h.joins() != c.joins {
				t.Errorf("%v, %d joins: %s\n%s", err, h.joins(), out, log)
			}
			if build, check := strings.Index(log, " build worker"), strings.Index(log, " worker check --hub https://"); build < 0 || check < build && !d.real && !h.login {
				t.Errorf("not built and checked first:\n%s", log)
			}
		})
	}
}

// After check_hub, requests go to the address it found, whatever the name says.
func TestHubAddressIsPinned(t *testing.T) {
	t.Parallel()
	_, h := newJoin(t, "Darwin", false)
	script := `set -euo pipefail
. ./join_hive.sh
TAILNET_RE='^127[.]0[.]0[.]1$' HIVE_NAME=demo HIVE_HUB=$1
if post /hive/join '{}' 2>/dev/null; then echo "sent before the check"; fi
check_hub
HIVE_HUB=http://name.invalid:${1##*:}
[ "$(key_status bad-key)" = 401 ] || echo "the key went elsewhere"
post /hive/join '{}'`
	bash := os.Getenv("HIVE_TEST_BASH")
	if bash == "" {
		bash = "bash"
	}
	out, err := exec.Command(bash, "-c", script, "hive", h.URL).CombinedOutput()
	if err != nil || !strings.HasSuffix(string(out), "\n201") || strings.Contains(string(out), "before") || strings.Contains(string(out), "elsewhere") || h.joins() != 1 {
		t.Errorf("%v: %s", err, out)
	}
}

func TestTailnetAddresses(t *testing.T) {
	for ip, want := range map[string]bool{"100.64.0.0": true, "100.99.1.2": true, "100.100.100.100": true, "100.127.255.255": true,
		"100.63.255.255": false, "100.128.0.0": false, "8.8.8.8": false, "127.0.0.1": false, "1100.64.0.1": false, "::ffff:100.64.0.1": false, "": false} {
		if err := exec.Command("bash", "-c", `. ./join_hive.sh; [[ $1 =~ $TAILNET_RE ]]`, "hive", ip).Run(); (err == nil) != want {
			t.Errorf("%q: %v", ip, err)
		}
	}
}

// Choosing another key in the guided setup must not cost the one in use: that goes
// only once ./hive has the new one.
func TestSetupKeepsTheKeyUntilThereIsANewOne(t *testing.T) {
	t.Parallel()
	d := &device{t: t, dir: t.TempDir()}
	d.write("hive", "#!/bin/sh\necho \"new key: ${HIVE_NEW_KEY:-no}\"\n", 0o700)
	d.write("data/worker/worker.key", "good-key", 0o600)
	scripts, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	script := `. "$1/join_hive.sh"; . "$1/setup.sh"
uname() { echo Linux; }
check_tailscale() { TSIP=100.64.0.9; }
check_docker() { :; }
check_hub() { HUB_IP=100.64.0.1; }
yes_no() { case $1 in Start*) ;; *) return 1 ;; esac; }
worker_setup`
	bash := os.Getenv("HIVE_TEST_BASH")
	if bash == "" {
		bash = "bash"
	}
	cmd := exec.Command(bash, "-c", script, "hive", scripts)
	cmd.Dir, cmd.Stdin = d.dir, strings.NewReader("http://hub.test:11600\ndemo\n\n\n\n\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "new key: 1") || d.read("data/worker/worker.key") != "good-key" {
		t.Errorf("%v, key %q: %s", err, d.read("data/worker/worker.key"), out)
	}
}
