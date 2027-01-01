package repository

import (
	"bytes"
	"log"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// recorder keeps everything written to it, and may be read at any time.
type recorder struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.Write(p)
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.String()
}

// screen is what a terminal of that width shows after out, wrapping included.
func screen(out string, width int) []string {
	rows, col := [][]byte{nil}, 0
	for len(out) > 0 {
		row := len(rows) - 1
		switch {
		case strings.HasPrefix(out, "\x1b[K"):
			rows[row], out = rows[row][:col], out[3:]
			continue
		case out[0] == '\r':
			col = 0
		case out[0] == '\n':
			rows, col = append(rows, nil), 0
		default:
			if col == width {
				rows, col, row = append(rows, nil), 0, row+1
			}
			rows[row] = append(rows[row][:col], out[0])
			col++
		}
		out = out[1:]
	}
	var lines []string
	for _, r := range rows {
		lines = append(lines, string(r))
	}
	return lines
}

func last(lines []string) string { return lines[len(lines)-1] }

// console sends the log to a console on a terminal of that width, or on a file
// if width is 0.
func console(t *testing.T, width int) (*Console, *recorder) {
	r := &recorder{}
	c := NewConsole(r)
	if width > 0 {
		c.width = func() int { return width }
	}
	flags, old := log.Flags(), log.Writer()
	log.SetFlags(0)
	log.SetOutput(c)
	t.Cleanup(func() { log.SetFlags(flags); log.SetOutput(old) })
	return c, r
}

// receive adds rate bytes every second.
func receive(p *Progress, done *uint64, total, rate uint64, seconds int) {
	for range seconds {
		time.Sleep(time.Second)
		*done += rate
		p.Update("", *done, total)
	}
	time.Sleep(600 * time.Millisecond)
	synctest.Wait()
}

func TestProgressLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, out := console(t, 80)
		p := c.Track("Ollama")
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if got := last(screen(out.String(), 80)); got != "Ollama: connecting (3s)" {
			t.Errorf("before the reply: %q", got)
		}
		done := uint64(0)
		p.Update("", 0, 200e6)
		receive(p, &done, 200e6, 2e6, 20)
		got := last(screen(out.String(), 80))
		if !regexp.MustCompile(`^Ollama: 20%, 40\.0 MB of 200\.0 MB, (1\.9|2\.0|2\.1) MB/s, about 1m\d\ds left$`).MatchString(got) {
			t.Errorf("line: %q", got)
		}

		// A log line goes above the progress line, whole.
		slog.Info("check-in done")
		lines := screen(out.String(), 80)
		if len(lines) != 2 || lines[0] != "INFO check-in done" || lines[1] != got {
			t.Errorf("with a log line: %q", lines)
		}

		time.Sleep(35 * time.Second)
		synctest.Wait()
		if got := last(screen(out.String(), 80)); !regexp.MustCompile(`^Ollama: no data for 3\ds, still trying \(20%, 40\.0 MB of 200\.0 MB\)$`).MatchString(got) {
			t.Errorf("stalled: %q", got)
		}
		receive(p, &done, 200e6, 2e6, 2)
		if got := last(screen(out.String(), 80)); !strings.HasPrefix(got, "Ollama: 22%") {
			t.Errorf("after a stall: %q", got)
		}
		p.Stop()
		if got := last(screen(out.String(), 80)); got != "" {
			t.Errorf("left behind: %q", got)
		}
	})
}

func TestProgressWithoutASize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, out := console(t, 80)
		p := c.Track("Ollama")
		defer p.Stop()
		done := uint64(0)
		p.Update("", 0, 0)
		receive(p, &done, 0, 2e6, 20)
		if got := last(screen(out.String(), 80)); !regexp.MustCompile(`^Ollama: 40\.0 MB, (1\.9|2\.0|2\.1) MB/s$`).MatchString(got) {
			t.Errorf("line: %q", got)
		}
		if strings.Contains(out.String(), "%") {
			t.Error("made up a percent")
		}
	})
}

func TestProgressNeverWraps(t *testing.T) {
	for _, width := range []int{1, 10, 20, 40, 60} {
		synctest.Test(t, func(t *testing.T) {
			c, out := console(t, width)
			p := c.Track("registry.example/some/very-long-model-name:latest\x1b[2J")
			done := uint64(0)
			p.Update("", 0, 200e6)
			receive(p, &done, 200e6, 2e6, 20)
			lines := screen(out.String(), width)
			if len(lines) != 1 || width >= 10 && !strings.HasPrefix(lines[0], "20%") {
				t.Errorf("width %d: %q", width, lines)
			}
			time.Sleep(40 * time.Second)
			p.Stop()
			if lines := screen(out.String(), width); len(lines) != 1 {
				t.Errorf("width %d, stalled: %q", width, lines)
			}
			if strings.Contains(out.String(), "[2J\x1b") || strings.Contains(out.String(), "\x1b[2J") {
				t.Error("passed on a control sequence")
			}
		})
	}
}

// What matters most, how far, how fast and how long, survives a narrow terminal.
func TestProgressOnANarrowTerminal(t *testing.T) {
	for width, want := range map[int]string{
		80: `^model qwen3:8b: 20%, 40\.0 MB of 200\.0 MB, \S+ MB/s, about 1m\d\ds left$`,
		60: `^20%, 40\.0 MB of 200\.0 MB, \S+ MB/s, about 1m\d\ds left$`,
		50: `^20%, \S+ MB/s, about 1m\d\ds left$`,
		30: `^20%, \S+ MB/s, 1m\d\ds left$`,
		20: `^20%, 1m\d\ds left$`,
		10: `^20%$`,
	} {
		synctest.Test(t, func(t *testing.T) {
			c, out := console(t, width)
			p := c.Track("model qwen3:8b")
			defer p.Stop()
			done := uint64(0)
			p.Update("", 0, 200e6)
			receive(p, &done, 200e6, 2e6, 20)
			if got := screen(out.String(), width); len(got) != 1 || !regexp.MustCompile(want).MatchString(got[0]) {
				t.Errorf("width %d: %q", width, got)
			}
			time.Sleep(40 * time.Second)
			synctest.Wait()
			if got := last(screen(out.String(), width)); width > 16 && !strings.Contains(got, "no data for 4") {
				t.Errorf("width %d, stalled: %q", width, got)
			}
		})
	}
}

func TestProgressInALogFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, out := console(t, 0)
		p := c.Track("Ollama")
		done := uint64(0)
		p.Update("", 0, 200e6)
		receive(p, &done, 200e6, 10e6, 20) // 5% a second
		p.Stop()
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 10 || !strings.HasPrefix(lines[0], "INFO Ollama: 10%, 20.0 MB of 200.0 MB") || !strings.HasPrefix(lines[9], "INFO Ollama: 100%") {
			t.Errorf("fast: %d lines\n%s", len(lines), out)
		}
		if strings.ContainsAny(out.String(), "\r\x1b") {
			t.Error("control characters in a log file")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		c, out := console(t, 0)
		p := c.Track("Ollama")
		done := uint64(0)
		p.Update("", 0, 200e6)
		receive(p, &done, 200e6, 1000, 95) // never reaches a percent
		if n := strings.Count(out.String(), "\n"); n != 3 {
			t.Errorf("slow: %d lines in 95s\n%s", n, out)
		}
		time.Sleep(31 * time.Second)
		p.Stop()
		if !strings.Contains(out.String(), "no data for 30s, still trying") {
			t.Errorf("stalled:\n%s", out)
		}
	})
}

// Ollama reports a model part by part, then steps that move no data.
func TestProgressInParts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, out := console(t, 80)
		p := c.Track("qwen")
		defer p.Stop()
		show := func(stage string, done, total uint64, wait time.Duration, want string) {
			t.Helper()
			p.Update(stage, done, total)
			time.Sleep(wait)
			synctest.Wait()
			if got := last(screen(out.String(), 80)); got != want {
				t.Errorf("%s: %q, want %q", stage, got, want)
			}
		}
		show("pulling manifest", 0, 0, 5*time.Second, "qwen: pulling manifest (5s)")
		show("pulling manifest", 0, 0, 30*time.Second, "qwen: no data for 35s, still trying (pulling manifest)")
		// Bytes kept from an earlier try don't count as speed.
		show("pulling aaa", 500e6, 1000e6, 5*time.Second, "qwen: 50%, 500.0 MB of 1.0 GB, 0 B/s")
		show("pulling bbb", 100, 1000, 5*time.Second, "qwen: part 2, 10%, 100 B of 1.0 kB, 0 B/s")
		show("verifying sha256 digest", 0, 0, 50*time.Second, "qwen: verifying sha256 digest (50s)")
	})
}
