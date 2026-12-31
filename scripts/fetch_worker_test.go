package scripts_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const key = "secret-key"

var program = bytes.Repeat([]byte("0123456789"), 200_000) // 2 MB

type fetched struct {
	out, dir string
	err      error
}

// fetch runs fetch_worker against h, on a terminal of that width or, for 0, on
// a pipe. The waits are short. meanwhile runs once the download has started.
func fetch(t *testing.T, width int, h http.HandlerFunc, meanwhile func(*exec.Cmd)) fetched {
	t.Helper()
	bash := os.Getenv("HIVE_TEST_BASH") // for macOS's bash 3.2
	if bash == "" {
		bash = "bash"
	}
	for _, need := range []string{bash, "curl"} {
		if _, err := exec.LookPath(need); err != nil {
			t.Skip("needs ", need)
		}
	}
	started := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "demo" || pass != key || r.URL.Path != "/hive/download/darwin-arm64" {
			w.WriteHeader(401)
			return
		}
		started <- struct{}{}
		h(w, r)
	}))
	defer s.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "key"), []byte(key+"\n"), 0o600)
	script := `set -euo pipefail
. ./join_hive.sh
. ./fetch_worker.sh
die() { echo "hive: $*" >&2; exit 1; }
QUIET=1 LOG_EVERY=2 GIVE_UP=2
terminal=$3
columns() { [ "$terminal" = 0 ] || echo "$terminal"; }
fetch_worker "$1" demo "$2/key" "$2/bin/hive-worker"
echo finished`
	var out bytes.Buffer
	cmd := exec.Command(bash, "-c", script, "hive", s.URL, dir, strconv.Itoa(width))
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if meanwhile != nil {
		<-started
		time.Sleep(1200 * time.Millisecond)
		meanwhile(cmd)
	}
	err := cmd.Wait()
	f := fetched{out.String(), filepath.Join(dir, "bin"), err}
	if strings.Contains(f.out, key) {
		t.Errorf("printed the key: %q", f.out)
	}
	return f
}

// left is what the download left in bin.
func (f fetched) left() []string {
	var names []string
	files, _ := os.ReadDir(f.dir)
	for _, e := range files {
		names = append(names, e.Name())
	}
	return names
}

func slowly(sized bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if sized {
			w.Header().Set("Content-Length", strconv.Itoa(len(program)))
		}
		for i := range 20 {
			w.Write(program[len(program)*i/20 : len(program)*(i+1)/20])
			w.(http.Flusher).Flush()
			time.Sleep(200 * time.Millisecond)
		}
	}
}

func half(w http.ResponseWriter) {
	w.Header().Set("Content-Length", strconv.Itoa(len(program)))
	w.Write(program[:len(program)/2])
	w.(http.Flusher).Flush()
}

func TestFetchShowsProgress(t *testing.T) {
	for name, c := range map[string]struct {
		width int
		sized bool
		want  string
	}{
		"wide":      {80, true, `worker program: \d+%, \S+ [kM]B of 2\.0 MB, \S+ kB/s, about \ds left`},
		"narrow":    {40, true, `\d+%, \S+ kB/s, about \ds left`},
		"tiny":      {8, true, `\d+%`},
		"no size":   {80, false, `worker program: \S+ [kM]B, \S+ kB/s`},
		"log":       {0, true, `(?m)^worker program: \d+%, \S+ [kM]B of 2\.0 MB, \S+ kB/s, about \ds left$`},
		"log again": {0, false, `(?m)^worker program: \S+ [kM]B, \S+ kB/s$`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := fetch(t, c.width, slowly(c.sized), nil)
			b, _ := os.ReadFile(filepath.Join(f.dir, "hive-worker"))
			info, err := os.Stat(filepath.Join(f.dir, "hive-worker"))
			if f.err != nil || !bytes.Equal(b, program) || err != nil || info.Mode()&0o100 == 0 || len(f.left()) != 1 {
				t.Fatalf("%v, %d bytes, left %v: %q", f.err, len(b), f.left(), f.out)
			}
			if !regexp.MustCompile(c.want).MatchString(f.out) {
				t.Errorf("output: %q", f.out)
			}
			if !c.sized && strings.Contains(f.out, "%") {
				t.Errorf("made up a percent: %q", f.out)
			}
			if c.width == 0 {
				if n := strings.Count(f.out, "\n"); strings.ContainsAny(f.out, "\r\x1b") || c.sized && (n < 5 || n > 14) {
					t.Errorf("log of %d lines: %q", n, f.out)
				}
				return
			}
			frames := strings.Split(f.out, "\r\x1b[K")
			for _, frame := range frames[1 : len(frames)-1] {
				if len(frame) >= c.width {
					t.Errorf("wraps at %d: %q", c.width, frame)
				}
			}
			if frames[len(frames)-1] != "finished\n" {
				t.Errorf("left on the line: %q", f.out)
			}
		})
	}
}

func TestFetchFailsClearly(t *testing.T) {
	for name, c := range map[string]struct {
		serve http.HandlerFunc
		want  []string
	}{
		"dropped":  {func(w http.ResponseWriter, _ *http.Request) { half(w); panic(http.ErrAbortHandler) }, []string{"failed: curl"}},
		"stalled":  {func(w http.ResponseWriter, r *http.Request) { half(w); <-r.Context().Done() }, []string{"no data for 1s, still trying (50%", "failed: no data for 2s"}},
		"no reply": {func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, []string{"no data for 1s, still trying", "failed: no data for 2s"}},
		"missing":  {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }, []string{"failed: the hub answered HTTP 404"}},
	} {
		for _, width := range []int{0, 80} {
			t.Run(name+" "+strconv.Itoa(width), func(t *testing.T) {
				t.Parallel()
				f := fetch(t, width, c.serve, nil)
				for _, want := range append(c.want, "./hive worker up") {
					if !strings.Contains(f.out, want) {
						t.Errorf("no %q in %q", want, f.out)
					}
				}
				if f.err == nil || len(f.left()) != 0 || strings.Contains(f.out, "Terminated") {
					t.Errorf("%v, left %v: %q", f.err, f.left(), f.out)
				}
			})
		}
	}
}

func TestFetchStopsOnCtrlC(t *testing.T) {
	gone := make(chan struct{})
	f := fetch(t, 80, func(w http.ResponseWriter, r *http.Request) { half(w); <-r.Context().Done(); close(gone) }, func(cmd *exec.Cmd) {
		if args, err := exec.Command("ps", "-Ao", "args").Output(); err != nil || bytes.Contains(args, []byte(key)) {
			t.Errorf("key in the process list, or no list: %v", err)
		}
		// As a terminal does: to every process of the script.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
			t.Error(err)
		}
	})
	if f.err == nil || len(f.left()) != 0 || !strings.HasSuffix(f.out, "\r\x1b[K") {
		t.Errorf("%v, left %v: %q", f.err, f.left(), f.out)
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Error("curl is still running")
	}
}
