package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

const device = `{"name":"alpha","address":"100.64.0.1:11500","ollama_version":"0.40.26","ram_bytes":8600000000,"max_disk_bytes":50000000000`

func TestOverviewTellsAFullDiskFromAnUnknownOne(t *testing.T) {
	r := newAdminRig(t)
	for report, unknown := range map[string]bool{
		device + `,"free_disk_bytes":0}`:                          false, // full, or an older worker
		device + `,"free_disk_bytes":0,"free_disk_unknown":true}`: true,
	} {
		r.checkin(report)
		if body := r.want(200, "", "GET", "/overview", r.admin, "", ""); strings.Contains(body, `"free_disk_unknown":true`) != unknown {
			t.Errorf("%s: %s", report, body)
		}
	}
}

func TestWorkerSaysWhenItCannotReadItsDisk(t *testing.T) {
	r := newRig(t)
	r.hosts["beta"].diskUnknown = true
	r.sync(t)
	key, _ := r.admin.ViewerKey()
	_, body, _ := do(t, "GET", r.hub.URL+"/hive/api/v1/overview", key, "")
	var o entity.Overview
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatal(err)
	}
	if a, b := o.Workers[0], o.Workers[1]; a.FreeDiskUnknown || a.FreeDiskBytes != 100e9 || !b.FreeDiskUnknown {
		t.Errorf("alpha %+v, beta %+v", a.WorkerDetails, b.WorkerDetails)
	}
}

// memoryRig is a worker with a clock of its own; sent is its last report, as raw JSON.
type memoryRig struct {
	t      *testing.T
	clock  time.Time
	host   host
	ollama *fakeOllama
	w      usecase.WorkerUsecase
	sent   []byte
}

func newMemoryRig(t *testing.T) *memoryRig {
	m := &memoryRig{t: t, clock: time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)}
	m.ollama = &fakeOllama{installed: []string{"qwen"}}
	ollama := httptest.NewServer(m.ollama)
	t.Cleanup(ollama.Close)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.sent, _ = io.ReadAll(r.Body)
		io.WriteString(w, `{"models":[],"keep":[]}`)
	}))
	t.Cleanup(hub.Close)
	m.w = usecase.NewWorkerUsecase(usecase.WorkerConfig{Name: "alpha", Address: "100.64.0.1:11500", OllamaURL: ollama.URL,
		Ollama: repository.NewOllamaRepository(ollama.URL), Hub: repository.NewHubRepository(hub.URL, "key", netip.Addr.IsLoopback),
		Host: &m.host, Upstream: repository.NewUpstreamRepository(), Now: func() time.Time { return m.clock }})
	return m
}

// after moves the clock, checks in with this share of the 48 GB in use, and
// returns what the hub was told.
func (m *memoryRig) after(d time.Duration, percent uint64) *entity.MemoryUse {
	m.t.Helper()
	m.clock, m.host.memoryUsed = m.clock.Add(d), 48e9/100*percent
	if err := m.w.Sync(context.Background()); err != nil {
		m.t.Fatal(err)
	}
	var r entity.Report
	if err := json.Unmarshal(m.sent, &r); err != nil {
		m.t.Fatal(err)
	}
	return r.MemoryUse
}

func (m *memoryRig) want(got *entity.MemoryUse, percent float64, seconds int) {
	m.t.Helper()
	if got == nil || got.AveragePercent != percent || got.Seconds != seconds {
		m.t.Fatalf("got %+v, want %v%% over %ds", got, percent, seconds)
	}
}

func TestMemoryUseIsAveragedOverFiveMinutes(t *testing.T) {
	m := newMemoryRig(t)
	if got := m.after(0, 0); got != nil {
		t.Fatalf("unreadable memory was reported: %+v", got)
	}
	m.want(m.after(0, 20), 20, 0) // one reading covers no time yet
	m.want(m.after(10*time.Second, 40), 30, 10)
	m.want(m.after(10*time.Second, 0), 30, 20) // a failed reading adds nothing
	// Readings older than the window no longer count, and it claims no more than 5 minutes.
	var got *entity.MemoryUse
	for range 40 {
		got = m.after(10*time.Second, 80)
	}
	m.want(got, 80, 300)
	// A device that slept starts again, instead of averaging in the past.
	m.want(m.after(8*time.Hour, 10), 10, 0)
	// So does one whose clock was set back.
	m.want(m.after(-time.Hour, 50), 50, 0)
}

func TestOverviewShowsMemoryUseOnlyWhenReported(t *testing.T) {
	r := newAdminRig(t)
	r.checkin(device + `,"memory_use":{"average_percent":62.4,"seconds":300}}`)
	if u := r.overview().Workers[0].MemoryUse; u == nil || u.AveragePercent != 62.4 || u.Seconds != 300 {
		t.Fatalf("got %+v", u)
	}
	// Draining keeps what was known, like every other value.
	r.checkin(`{"name":"alpha","address":"100.64.0.1:11500","draining":true}`)
	if r.overview().Workers[0].MemoryUse == nil {
		t.Error("lost while draining")
	}
	// An older worker sends nothing; a value that cannot be true is no better.
	for _, report := range []string{device + `}`, device + `,"memory_use":{}}`, device + `,"memory_use":{"average_percent":500,"seconds":300}}`,
		device + `,"memory_use":{"average_percent":50,"seconds":-1}}`} {
		r.checkin(report)
		if body := r.want(200, "", "GET", "/overview", r.admin, "", ""); strings.Contains(body, "memory_use") {
			t.Errorf("%s: %s", report, body)
		}
	}
}

// oldReport is what the hub read from a check-in before memory use was added.
type oldReport struct {
	Name          string                  `json:"name"`
	Address       string                  `json:"address"`
	RAMBytes      uint64                  `json:"ram_bytes"`
	FreeDiskBytes uint64                  `json:"free_disk_bytes"`
	OllamaVersion string                  `json:"ollama_version"`
	Installed     []entity.InstalledModel `json:"installed"`
	MemoryUse     *struct {
		AveragePercent float64 `json:"average_percent"`
		Seconds        int     `json:"seconds"`
	} `json:"memory_use"`
}

func TestAnOlderHubReadsANewerWorker(t *testing.T) {
	m := newMemoryRig(t)
	m.ollama.ps = loaded(25, 0)
	m.after(0, 50)
	if !strings.Contains(string(m.sent), `"models_percent":25`) {
		t.Fatalf("sent %s", m.sent)
	}
	var old oldReport
	if err := json.Unmarshal(m.sent, &old); err != nil {
		t.Fatal(err)
	}
	if old.Name != "alpha" || old.RAMBytes != 48e9 || old.FreeDiskBytes != 100e9 || old.OllamaVersion == "" || len(old.Installed) != 1 ||
		old.MemoryUse == nil || old.MemoryUse.AveragePercent != 50 {
		t.Errorf("got %+v", old)
	}
}

// loaded is one entry of /api/ps, with shares of the rig's 48 GB.
func loaded(percent, vramPercent uint64) string {
	return fmt.Sprintf(`{"name":"qwen:latest","size":%d,"size_vram":%d}`, uint64(48e9)/100*percent, uint64(48e9)/100*vramPercent)
}

func (m *memoryRig) wantModels(got *entity.MemoryUse, percent float64) {
	m.t.Helper()
	if got == nil || got.ModelsPercent == nil || *got.ModelsPercent != percent {
		b, _ := json.Marshal(got)
		m.t.Fatalf("got %s, want models at %v%%", b, percent)
	}
}

// On a Mac the GPU's memory is the device's, so all of a loaded model counts.
func TestMemoryOfLoadedModelsIsAveragedWithMemoryUse(t *testing.T) {
	m := newMemoryRig(t)
	m.host.unified = true
	m.wantModels(m.after(0, 20), 0) // nothing loaded is a known 0
	m.ollama.ps = loaded(25, 25)
	m.wantModels(m.after(10*time.Second, 50), 12.5)
	m.ollama.ps = loaded(25, 25) + "," + loaded(5, 5)
	got := m.after(10*time.Second, 50)
	m.want(got, 40, 20)
	m.wantModels(got, 18.3)
	// The models' part covers the same window as the total.
	m.ollama.ps = ""
	for range 40 {
		got = m.after(10*time.Second, 30)
	}
	m.want(got, 30, 300)
	m.wantModels(got, 0)
}

// A graphics card has memory of its own: what is in it is not the device's.
func TestMemoryOfAGraphicsCardDoesNotCount(t *testing.T) {
	for name, c := range map[string]struct {
		ps   string
		want float64
	}{
		"all on the card": {loaded(25, 25), 0},
		"partly":          {loaded(25, 20), 5},
		"CPU only":        {loaded(25, 0), 25},
		"nonsense":        {loaded(25, 30) + "," + loaded(10, 0), 10},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMemoryRig(t)
			m.ollama.ps = c.ps
			m.wantModels(m.after(0, 50), c.want)
		})
	}
}

// The total leaves out file-backed pages, which a loaded model may be made of.
func TestModelsNeverTakeMoreThanTheMemoryInUse(t *testing.T) {
	m := newMemoryRig(t)
	m.host.unified = true
	m.ollama.ps = loaded(60, 60)
	m.wantModels(m.after(0, 20), 20)
	// Each reading is limited, not only the average: a later one cannot use up
	// the room a former one did not have.
	m.ollama.ps = loaded(60, 60)
	got := m.after(10*time.Second, 80)
	m.want(got, 50, 10)
	m.wantModels(got, 40)
}

func TestMemoryOfModelsIsLeftOutWhenOllamaGivesNoSize(t *testing.T) {
	m := newMemoryRig(t)
	m.ollama.ps = `{"name":"qwen:latest"}`
	got := m.after(0, 50)
	m.want(got, 50, 0)
	if got.ModelsPercent != nil || strings.Contains(string(m.sent), "models_percent") {
		t.Fatalf("sent %s", m.sent)
	}
}

// The models' part and the total are of the same readings, or it is left out: a
// reading without it would shift one average and not the other.
func TestMemoryOfModelsCoversTheSameReadingsAsMemoryUse(t *testing.T) {
	m := newMemoryRig(t)
	m.ollama.ps = loaded(5, 0)
	m.wantModels(m.after(0, 10), 5)
	m.ollama.psFails = true
	m.clock, m.host.memoryUsed = m.clock.Add(10*time.Second), 48e9/100*90
	if err := m.w.Sync(context.Background()); err == nil {
		t.Fatal("a check-in without /api/ps succeeded")
	}
	m.ollama.psFails, m.ollama.ps = false, loaded(90, 0)
	got := m.after(10*time.Second, 90)
	m.want(got, 63.3, 20)
	if got.ModelsPercent != nil {
		t.Fatalf("models at %v%% of readings that do not all have it", *got.ModelsPercent)
	}
	// Once that reading has left the window, the part is back.
	for range 40 {
		got = m.after(10*time.Second, 90)
	}
	m.wantModels(got, 90)
}

// The sizes are for display only: one that cannot be true must not stop the worker.
func TestNegativeModelSizesDoNotFailACheckIn(t *testing.T) {
	for _, ps := range []string{`{"name":"qwen:latest","size":-1,"size_vram":0}`, `{"name":"qwen:latest","size":1000,"size_vram":-1}`} {
		m := newMemoryRig(t)
		m.ollama.ps = ps
		got := m.after(0, 50)
		m.want(got, 50, 0)
		if got.ModelsPercent != nil || !strings.Contains(string(m.sent), `"loaded":["qwen:latest"]`) {
			t.Errorf("%s: sent %s", ps, m.sent)
		}
	}
}

func TestOverviewNeverShowsMoreInModelsThanInUse(t *testing.T) {
	r := newAdminRig(t)
	for sent, want := range map[string]string{
		`{"average_percent":62.4,"seconds":300,"models_percent":37.5}`: `{"average_percent":62.4,"seconds":300,"models_percent":37.5}`,
		`{"average_percent":62.4,"seconds":300,"models_percent":0}`:    `{"average_percent":62.4,"seconds":300,"models_percent":0}`,
		`{"average_percent":62.4,"seconds":300,"models_percent":90}`:   `{"average_percent":62.4,"seconds":300,"models_percent":62.4}`,
		`{"average_percent":62.4,"seconds":300,"models_percent":-1}`:   `{"average_percent":62.4,"seconds":300}`,
		// An older worker.
		`{"average_percent":62.4,"seconds":300}`: `{"average_percent":62.4,"seconds":300}`,
	} {
		r.checkin(device + `,"memory_use":` + sent + `}`)
		body := r.want(200, "", "GET", "/overview", r.admin, "", "")
		var o struct {
			Workers []struct {
				MemoryUse json.RawMessage `json:"memory_use"`
			}
		}
		if err := json.Unmarshal([]byte(body), &o); err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if err := json.Compact(&got, o.Workers[0].MemoryUse); err != nil || got.String() != want {
			t.Errorf("%s: got %s, %v", sent, got.String(), err)
		}
	}
}

// A running download takes disk space before its model counts as installed.
func TestOverviewSaysWhenAWorkerIsDownloading(t *testing.T) {
	r := newAdminRig(t)
	for _, c := range []struct {
		pulling string
		want    bool
	}{
		{`{}`, false},
		{`{"big:1b":"pulling abc 40%"}`, true}, // counts though no longer assigned
		{`{"big:1b":"failed: no such model"}`, false},
	} {
		r.checkin(device + `,"pulling":` + c.pulling + `}`)
		if body := r.want(200, "", "GET", "/overview", r.admin, "", ""); strings.Contains(body, `"downloading":true`) != c.want {
			t.Errorf("%s: %s", c.pulling, body)
		}
	}
}
