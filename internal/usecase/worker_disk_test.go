package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
)

// layer is one file of a model in the fake Ollama; lose is how much of its
// progress Ollama takes back once, as it does when a part is tried again.
type layer struct{ size, have, lose uint64 }

// device is a made-up disk with an Ollama that downloads to it, 1 GB at a time.
// It is also the worker's host and hub.
type device struct {
	t *testing.T

	mu        sync.Mutex
	free      uint64
	unknown   bool
	lowest    uint64 // the least free space there ever was
	layers    []layer
	installed []entity.InstalledModel
	pulls     int
	failAt    uint64 // the connection breaks when a layer has this much
	onStep    func() // called with mu held, after each GB
	now       time.Time
	assigned  []string
	last      entity.Report

	u *WorkerUsecaseImpl
}

func newDevice(t *testing.T, free uint64, limits entity.Limits, layers ...layer) *device {
	d := &device{t: t, free: free, lowest: free, layers: layers, assigned: []string{"qwen"}, now: time.Now()}
	s := httptest.NewServer(d)
	t.Cleanup(s.Close)
	d.u = NewWorkerUsecase(WorkerConfig{Ollama: repository.NewOllamaRepository(s.URL), Hub: d, Host: d, Limits: limits,
		Now: func() time.Time { d.mu.Lock(); defer d.mu.Unlock(); return d.now }})
	return d
}

func (*device) RAMBytes() uint64                               { return 48e9 }
func (*device) MemoryUsedBytes(context.Context) (uint64, bool) { return 0, false }
func (*device) Exposure(context.Context, string) string        { return "" }
func (d *device) FreeDiskBytes() (uint64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unknown {
		return 0, false
	}
	return d.free, true
}

func (d *device) Checkin(_ context.Context, r entity.Report) (entity.CheckinReply, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last = r
	reply := entity.CheckinReply{Keep: d.assigned}
	for _, name := range d.assigned {
		reply.Models = append(reply.Models, entity.Assignment{Name: name})
	}
	return reply, nil
}

func (d *device) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/pull":
		d.pull(w, r)
	case "/api/tags":
		d.mu.Lock()
		defer d.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"models": d.installed})
	default:
		io.WriteString(w, `{}`)
	}
}

func (d *device) pull(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.pulls++
	d.mu.Unlock()
	io.WriteString(w, `{"status":"pulling manifest"}`+"\n")
	total := uint64(0)
	for i := range d.layers {
		l := &d.layers[i]
		total += l.size
		counted := l.have
		// The worker gets ample time for its first look at a part: the tests
		// at the exact limit need it to come before the disk changes.
		pause := 200 * time.Millisecond
		for {
			fmt.Fprintf(w, `{"status":"pulling layer%d","total":%d,"completed":%d}`+"\n", i, l.size, counted)
			w.(http.Flusher).Flush()
			if l.have == l.size {
				break
			}
			select { // a moment for the worker to hang up
			case <-r.Context().Done():
				return
			case <-time.After(pause):
				pause = 20 * time.Millisecond
			}
			d.mu.Lock()
			step := min(1e9, l.size-l.have)
			if d.free < step {
				d.free, d.lowest = 0, 0
				d.mu.Unlock()
				io.WriteString(w, `{"error":"write: no space left on device"}`+"\n")
				return
			}
			l.have, d.free = l.have+step, d.free-step
			d.lowest = min(d.lowest, d.free)
			if d.onStep != nil {
				d.onStep()
			}
			broken := d.failAt > 0 && l.have >= d.failAt
			d.mu.Unlock()
			if broken {
				io.WriteString(w, `{"error":"connection reset"}`+"\n")
				return
			}
			counted = l.have
			if l.lose > 0 && l.have > l.lose {
				counted, l.lose = l.have-l.lose, 0
			}
		}
	}
	d.mu.Lock()
	d.installed = append(d.installed, entity.InstalledModel{Name: "qwen", Size: total})
	d.mu.Unlock()
	io.WriteString(w, `{"status":"success"}`+"\n")
}

// sync checks in after this much time, lets a download end, and checks in
// again at the same moment so that the hub hears how it went.
func (d *device) sync(after time.Duration) entity.Report {
	d.t.Helper()
	d.set(func() { d.now = d.now.Add(after) })
	for range 2 {
		if err := d.u.Sync(d.t.Context()); err != nil {
			d.t.Fatal(err)
		}
		d.u.Wait()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.last
}

func (d *device) set(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

func (d *device) wantPulls(n int) {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pulls != n {
		d.t.Errorf("%d downloads were started, want %d", d.pulls, n)
	}
}

func (d *device) wantInstalled(yes bool) {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if (len(d.installed) > 0) != yes {
		d.t.Errorf("installed: %v, want %v; lowest free space %d", d.installed, yes, d.lowest)
	}
}

// wantRefused checks what an older hub shows (the text) and a newer one (the state).
func wantRefused(t *testing.T, r entity.Report, state entity.AssignmentState, words ...string) {
	t.Helper()
	if r.TooBig["qwen"] != state {
		t.Errorf("state %q, want %q", r.TooBig["qwen"], state)
	}
	for _, word := range append(words, entity.PullFailed) {
		if !strings.Contains(r.Pulling["qwen"], word) {
			t.Errorf("reported %q, want %q in it", r.Pulling["qwen"], word)
		}
	}
}

func TestDownloadLargerThanTheFreeDiskIsRefusedOnce(t *testing.T) {
	d := newDevice(t, 30e9, entity.Limits{}, layer{size: 40e9})
	r := d.sync(0)
	if d.lowest < 25e9 {
		t.Errorf("the download went on until %d bytes were free", d.lowest)
	}
	wantRefused(t, r, entity.AssignmentTooBigDisk, "needs 45.0 GB", "5.0 GB kept free")
	for range 20 { // an hour and a half
		r = d.sync(5 * time.Minute)
	}
	d.wantPulls(1)
	wantRefused(t, r, entity.AssignmentTooBigDisk, "needs 45.0 GB")

	d.set(func() { d.free = 46e9 })
	if r = d.sync(5 * time.Minute); len(r.Pulling)+len(r.TooBig) > 0 {
		t.Errorf("still reported: %v %v", r.Pulling, r.TooBig)
	}
	d.wantPulls(2)
	d.wantInstalled(true)
}

func TestDownloadLeavesTheReserveFree(t *testing.T) {
	d := newDevice(t, 24e9, entity.Limits{}, layer{size: 20e9})
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "needs 25.0 GB", "only 24.0 GB is free")
	d.wantInstalled(false)

	d = newDevice(t, 25e9, entity.Limits{}, layer{size: 20e9})
	d.sync(0)
	d.wantInstalled(true)
}

func TestDownloadCountsWhatIsAlreadyFetched(t *testing.T) {
	// 30 of 40 GB are on the disk, so 10 more need 15 GB free.
	d := newDevice(t, 16e9, entity.Limits{}, layer{size: 40e9, have: 30e9})
	d.sync(0)
	d.wantInstalled(true)

	d = newDevice(t, 14e9, entity.Limits{}, layer{size: 40e9, have: 30e9})
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "needs 15.0 GB", "10.0 GB to download", "only 14.0 GB is free")
}

// Ollama takes back the progress of a part it tries again, but the disk space
// stays taken and is written over.
func TestRetriedPartDoesNotCountTwice(t *testing.T) {
	d := newDevice(t, 25e9, entity.Limits{}, layer{size: 20e9, lose: 8e9})
	d.sync(0)
	d.wantInstalled(true)
}

func TestLaterPartOfAModelIsCheckedToo(t *testing.T) {
	d := newDevice(t, 20e9, entity.Limits{}, layer{size: 10e9}, layer{size: 9e9})
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "9.0 GB to download")
	d.wantInstalled(false)

	// A part that was there already does not lower the reserve.
	d = newDevice(t, 13e9, entity.Limits{}, layer{size: 10e9, have: 10e9}, layer{size: 9e9})
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "needs 14.0 GB")
	d.wantInstalled(false)

	// Each part is within the allowance; together they are not.
	d = newDevice(t, 100e9, entity.Limits{MaxDiskBytes: 15e9}, layer{size: 10e9}, layer{size: 9e9})
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "needs 19.0 GB", "15.0 GB")
	d.wantInstalled(false)
}

func TestDownloadStopsWhenSomethingElseFillsTheDisk(t *testing.T) {
	// A little less room than at the start is no reason to throw a download away.
	d := newDevice(t, 25e9, entity.Limits{}, layer{size: 20e9})
	d.onStep = func() {
		if d.free > 15e9 && d.free < 16e9+1 {
			d.free -= 1e9
		}
	}
	d.sync(0)
	d.wantInstalled(true)

	d = newDevice(t, 40e9, entity.Limits{}, layer{size: 20e9})
	d.onStep = func() {
		if d.layers[0].have == 5e9 {
			d.free = 10e9
		}
	}
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "only ")
	d.wantInstalled(false)
	if d.lowest < entity.DiskReserve/2 {
		t.Errorf("only %d bytes were left", d.lowest)
	}
}

func TestDownloadOverTheLimitsIsRefusedOnce(t *testing.T) {
	for name, c := range map[string]struct {
		limits entity.Limits
		state  entity.AssignmentState
		words  []string
	}{
		"disk":   {entity.Limits{MaxDiskBytes: 30e9}, entity.AssignmentTooBigDisk, []string{"needs 40.0 GB", "30.0 GB"}},
		"memory": {entity.Limits{MaxMemoryBytes: 30e9}, entity.AssignmentTooBigMemory, []string{"needs 48.0 GB", "30.0 GB"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDevice(t, 500e9, c.limits, layer{size: 40e9})
			wantRefused(t, d.sync(0), c.state, c.words...)
			wantRefused(t, d.sync(time.Hour), c.state, c.words...)
			d.wantPulls(1)
		})
	}
}

func TestFullAllowanceSaysSo(t *testing.T) {
	d := newDevice(t, 500e9, entity.Limits{MaxDiskBytes: 30e9}, layer{size: 1e9})
	d.installed = []entity.InstalledModel{{Name: "other", Size: 30e9}}
	wantRefused(t, d.sync(0), entity.AssignmentTooBigDisk, "30.0 GB")
	d.wantPulls(0)
	d.set(func() { d.installed = nil })
	d.sync(10 * time.Second)
	d.wantInstalled(true)
}

func TestReassignedModelIsTriedAgain(t *testing.T) {
	d := newDevice(t, 30e9, entity.Limits{}, layer{size: 40e9})
	d.sync(0)
	d.set(func() { d.assigned = nil })
	if r := d.sync(5 * time.Minute); len(r.Pulling)+len(r.TooBig)+len(r.Fetched) > 0 {
		t.Errorf("still reported: %+v", r)
	}
	d.set(func() { d.assigned = []string{"qwen"} })
	d.sync(10 * time.Second)
	d.wantPulls(2)
}

func TestUnknownFreeDiskIsNotChecked(t *testing.T) {
	d := newDevice(t, 30e9, entity.Limits{}, layer{size: 29e9})
	d.unknown = true
	d.sync(0)
	d.wantInstalled(true)
}

func TestFailedDownloadReportsWhatItFetched(t *testing.T) {
	d := newDevice(t, 100e9, entity.Limits{}, layer{size: 20e9})
	d.failAt = 12e9
	r := d.sync(0)
	if !strings.Contains(r.Pulling["qwen"], "connection reset") || len(r.TooBig) > 0 {
		t.Errorf("reported %v %v", r.Pulling, r.TooBig)
	}
	// The last GB arrived after the last progress line.
	if r.Fetched["qwen"] != 11e9 {
		t.Errorf("fetched %d", r.Fetched["qwen"])
	}
	d.sync(time.Minute)
	d.wantPulls(1)
	d.failAt = 0
	if r = d.sync(5 * time.Minute); len(r.Fetched) > 0 {
		t.Errorf("fetched %v after the end", r.Fetched)
	}
	d.wantInstalled(true)
}
