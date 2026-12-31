package repository

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

// Console is where a worker writes its log. On a terminal it keeps the progress
// of a download on the last line, under the log lines written through it. In a
// file or a pipe, progress is an occasional log line instead.
type Console struct {
	out   io.Writer
	width func() int // nil when out is not a terminal
	tick  time.Duration
	quiet time.Duration // how long without data before saying so

	mu   sync.Mutex
	line string
}

func NewConsole(out io.Writer) *Console {
	c := &Console{out: out, tick: 500 * time.Millisecond, quiet: 30 * time.Second}
	if f, ok := out.(*os.File); ok && term.IsTerminal(int(f.Fd())) && os.Getenv("TERM") != "dumb" {
		c.width = func() int {
			if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
				return w
			}
			return 80
		}
	}
	return c
}

const clearLine = "\r\x1b[K"

// Write puts whole log lines above the progress line.
func (c *Console) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.line == "" {
		return c.out.Write(p)
	}
	if _, err := fmt.Fprintf(c.out, "%s%s%s", clearLine, p, c.line); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *Console) draw(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.line = line
	fmt.Fprint(c.out, clearLine, line)
}

// Track shows the progress of one download at a time, until Stop.
func (c *Console) Track(name string) *Progress {
	now := time.Now()
	p := &Progress{console: c, name: printable(name), began: now, moved: now, printed: now,
		stop: make(chan struct{}), stopped: make(chan struct{})}
	go p.run()
	return p
}

type sample struct {
	at   time.Time
	done uint64
}

type Progress struct {
	console       *Console
	name          string
	stop, stopped chan struct{}

	mu          sync.Mutex
	stage       string
	part        int
	done, total uint64
	began       time.Time // of this stage
	moved       time.Time // when data last arrived
	samples     []sample  // the last few seconds, for the speed

	// For plain lines: the last one, its tenth of the total, and if it was a stall.
	printed time.Time
	tenth   uint64
	stalled bool
}

// Update sets how many bytes of the stage have arrived. A total of 0 is unknown.
func (p *Progress) Update(stage string, done, total uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if stage != p.stage || p.samples == nil && total+done > 0 {
		p.stage, p.began, p.moved, p.tenth = stage, now, now, 0
		p.samples = []sample{{now, done}}
		if total > 0 {
			p.part++
		}
	}
	if done > p.done {
		p.moved = now
	}
	if done < p.done { // a part is being tried again
		p.samples = []sample{{now, done}}
	}
	p.done, p.total = done, total
}

// Stop removes the progress line.
func (p *Progress) Stop() {
	close(p.stop)
	<-p.stopped
}

func (p *Progress) run() {
	defer close(p.stopped)
	t := time.NewTicker(p.console.tick)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			if p.console.width != nil {
				p.console.draw("")
			}
			return
		case <-t.C:
		}
		texts, due := p.texts()
		full := p.name + ": " + texts[0]
		if p.console.width != nil {
			p.console.draw(firstFit(p.console.width()-1, append([]string{full}, texts...)))
		} else if due {
			slog.Info(full)
		}
	}
}

// firstFit is the first text that fits, or the start of the last.
func firstFit(width int, texts []string) string {
	for _, text := range texts {
		if len(text) <= width {
			return text
		}
	}
	text := texts[len(texts)-1]
	return text[:min(len(text), max(width, 0))]
}

// texts describe the download now, from the fullest to the shortest. due says
// that a log file should get a line.
func (p *Progress) texts() (texts []string, due bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	moving := p.total > 0 || p.done > 0
	short := "connecting"
	switch {
	case p.total > 0:
		short = fmt.Sprintf("%d%%", p.done*100/p.total)
	case p.done > 0:
		short = size(p.done)
	case p.stage != "":
		short = printable(p.stage)
	}
	text := short
	if p.total > 0 {
		text += fmt.Sprintf(", %s of %s", size(p.done), size(p.total))
		if p.part > 1 {
			text = fmt.Sprintf("part %d, %s", p.part, text)
		}
	}

	// Ollama's steps after a download, such as verifying, need no data.
	waiting := p.total > 0 && p.done < p.total || p.total == 0 && (p.stage == "" || strings.HasPrefix(p.stage, "pulling"))
	idle := now.Sub(p.moved)
	stalled := waiting && idle >= p.console.quiet
	switch {
	case stalled:
		none := "no data for " + span(idle)
		texts = []string{none + ", still trying (" + text + ")", none + ", still trying", none}
	case moving:
		speed := p.speed(now)
		rate := ", " + size(uint64(speed)) + "/s"
		texts = []string{text + rate, short + rate, short}
		if left := float64(p.total) - float64(p.done); left > 0 && speed > 0 && left/speed < 100*3600 {
			eta := span(time.Duration(left / speed * float64(time.Second)))
			about := ", about " + eta + " left"
			texts = []string{text + rate + about, short + rate + about, short + rate + ", " + eta + " left", short + ", " + eta + " left", short}
		}
	default:
		texts = []string{text + " (" + span(now.Sub(p.began)) + ")"}
	}

	tenth := uint64(0)
	if p.total > 0 {
		tenth = p.done * 10 / p.total
	}
	if due = tenth > p.tenth || stalled && !p.stalled || now.Sub(p.printed) >= 30*time.Second; due {
		p.printed, p.tenth = now, tenth
	}
	p.stalled = stalled
	return texts, due
}

// speed is in bytes a second, over the last ten seconds.
func (p *Progress) speed(now time.Time) float64 {
	p.samples = append(p.samples, sample{now, p.done})
	for len(p.samples) > 2 && now.Sub(p.samples[1].at) >= 10*time.Second {
		p.samples = p.samples[1:]
	}
	first := p.samples[0]
	if took := now.Sub(first.at).Seconds(); took > 0 {
		return float64(p.done-first.done) / took
	}
	return 0
}

func size(n uint64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	v, unit := float64(n)/1e3, "kB"
	for _, next := range []string{"MB", "GB", "TB"} {
		if v < 999.95 {
			break
		}
		v, unit = v/1e3, next
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}

func span(d time.Duration) string {
	if d >= time.Hour {
		return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
	}
	return d.Truncate(time.Second).String()
}

// printable keeps one byte per column, and no control characters.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, s)
}
