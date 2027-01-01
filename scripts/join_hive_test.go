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
	switch r.URL.Path {
	case "/hive/join":
		w.WriteHeader(201)
		fmt.Fprint(w, `{"code":"AAAA-BBBB","token":"tok"}`)
	case "/hive/join/poll":
		fmt.Fprint(w, `{"key":"new-key"}`)
	case "/hive/download/darwin-arm64":
		if !h.old {
			w.Header().Set("X-Hive-Worker-Https", "1")
		}
		if _, pass, _ := r.BasicAuth(); pass != "new-key" && pass != "good-key" {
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
		"proxies are not used": {joins: 1, want: "started worker up", change: func(d *device, _ *joinHub) {
			d.write(".curlrc", "proxy = http://127.0.0.1:1\n", 0o600)
			for _, name := range []string{"http_proxy", "https_proxy", "HTTPS_PROXY", "ALL_PROXY"} {
				d.env = append(d.env, name+"=http://127.0.0.1:1")
			}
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
			if c.joins > 0 {
				key = "new-key"
			}
			if got := d.read("home/worker.key"); got != key {
				t.Errorf("key %q, not %q", got, key)
			}
			if d.read("worker.env") != "" && c.fails {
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
	}{
		"joins":                    {newProgram, "", "", 1, false},
		"given a key":              {newProgram, "", "good-key", 0, false},
		"program refuses":          {badProgram, "", "", 0, true},
		"program refuses, old key": {badProgram, "bad-key", "", 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, h := newJoin(t, "Linux", true)
			d.typed = c.typed
			d.write("container", c.program, 0o700)
			if c.saved != "" {
				d.write("data/worker/worker.key", c.saved, 0o600)
			}
			out, err := d.up(h.URL)
			log := d.read("docker.log")
			if (err != nil) != c.fails || strings.HasSuffix(log, " up -d") == c.fails || h.joins() != c.joins {
				t.Errorf("%v, %d joins: %s\n%s", err, h.joins(), out, log)
			}
			if build, check := strings.Index(log, " build worker"), strings.Index(log, " worker check --hub https://"); build < 0 || check < build {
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
post /hive/join '{}'`
	bash := os.Getenv("HIVE_TEST_BASH")
	if bash == "" {
		bash = "bash"
	}
	out, err := exec.Command(bash, "-c", script, "hive", h.URL).CombinedOutput()
	if err != nil || !strings.HasSuffix(string(out), "\n201") || strings.Contains(string(out), "before") || h.joins() != 1 {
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
