package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

const config = `models:
  qwen:  { type: chat,      workers: [alpha, beta] }
  embed: { type: embedding, workers: [alpha], keep_loaded: true }
  huge:  { type: chat,      workers: [alpha], size_gb: 900 }
`

type fakeOllama struct {
	ps        string // the entries of /api/ps
	psFails   bool   // /api/ps does not answer
	mu        sync.Mutex
	name      string
	installed []string
	pulled    []string
	warmed    []string
	deleted   []string
}

func (f *fakeOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var in struct {
		Model  string
		Stream bool
	}
	json.NewDecoder(r.Body).Decode(&in)
	switch r.URL.Path {
	case "/api/show":
		caps := `["completion"]`
		if strings.HasPrefix(in.Model, "seer") {
			caps = `["completion","vision"]`
		}
		io.WriteString(w, `{"details":{"family":"qwen3","parameter_size":"751M","quantization_level":"Q4_K_M"},"model_info":{"qwen3.context_length":40960},"capabilities":`+caps+`}`)
	case "/api/version":
		io.WriteString(w, `{"version":"0.35.0"}`)
	case "/api/tags":
		var m []entity.InstalledModel
		for _, n := range f.installed {
			m = append(m, entity.InstalledModel{Name: n + ":latest", Size: 1000})
		}
		json.NewEncoder(w).Encode(map[string]any{"models": m})
	case "/api/ps":
		if f.psFails {
			http.Error(w, "busy", http.StatusInternalServerError)
			return
		}
		io.WriteString(w, `{"models":[`+f.ps+`]}`)
	case "/api/pull":
		f.installed, f.pulled = append(f.installed, in.Model), append(f.pulled, in.Model)
		io.WriteString(w, "{\"status\":\"success\"}\n")
	case "/api/delete":
		f.installed = slices.DeleteFunc(f.installed, func(n string) bool { return n+":latest" == in.Model })
		f.deleted = append(f.deleted, in.Model)
	case "/api/embed", "/api/generate":
		f.warmed = append(f.warmed, in.Model)
	default:
		if in.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
			io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":11}}\n\n")
			io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"from":"`+f.name+`","usage":{"prompt_tokens":3,"completion_tokens":5}}`)
	}
}

// route sends tailnet addresses to local test servers.
type route struct {
	to   map[string]string
	real repository.UpstreamRepository
}

func (u route) Send(ctx context.Context, base, path, key string, body []byte) (*http.Response, error) {
	return u.real.Send(ctx, u.to[strings.TrimPrefix(base, "http://")], path, key, body)
}

type host struct {
	exposure    string
	diskUnknown bool
	memoryUsed  uint64 // 0: cannot be read
	unified     bool   // as on a Mac
}

func (host) RAMBytes() uint64 { return 48e9 }
func (h *host) FreeDiskBytes() (uint64, bool) {
	if h.diskUnknown {
		return 0, false
	}
	return 100e9, true
}
func (h *host) UnifiedMemory() bool      { return h.unified }
func (*host) GuessesDisk() bool          { return false }
func (*host) LocateModels(string) bool   { return true }
func (*host) PartialBytes(string) uint64 { return 0 }
func (h *host) MemoryUsedBytes(context.Context) (uint64, bool) {
	return h.memoryUsed, h.memoryUsed > 0
}
func (h *host) Exposure(context.Context, string) string { return h.exposure }

type rig struct {
	hub     *httptest.Server
	admin   usecase.CredentialUsecase
	client  string
	workers map[string]usecase.WorkerUsecase
	hosts   map[string]*host
	servers map[string]*httptest.Server
	ollamas map[string]*fakeOllama
}

func newRig(t *testing.T) *rig { return newRigWith(t, config, "qwen") }

// newRigWith starts a hub and two workers that already have installed.
func newRigWith(t *testing.T, config string, installed ...string) *rig {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "hive.yaml")
	if err := os.WriteFile(cfgPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := repository.NewConfigRepository(filepath.Join(dir, "models.yaml"), cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	keys := repository.NewKeyRepository(filepath.Join(dir, "keys.json"))
	r := &rig{admin: usecase.NewCredentialUsecase(keys), workers: map[string]usecase.WorkerUsecase{},
		hosts: map[string]*host{}, servers: map[string]*httptest.Server{}, ollamas: map[string]*fakeOllama{}}
	if err := r.admin.Init(); err != nil {
		t.Fatal(err)
	}
	r.client, _ = r.admin.ClientKey()
	to := map[string]string{}
	workers := repository.NewWorkerRepository()
	usage := usecase.NewUsageUsecase(file_repository.NewUsageRepository(filepath.Join(dir, "usage.json")), nil, nil)
	adapters := file_repository.NewAdapterRepository(filepath.Join(dir, "adapters.json"))
	hub := usecase.NewHubUsecase(usecase.HubConfig{Keys: keys, Config: cfg, Adapters: adapters,
		Workers: workers, Upstream: route{to, repository.NewUpstreamRepository()}})
	dashboard := usecase.NewDashboardUsecase(usecase.DashboardConfig{Keys: keys, Config: cfg, Workers: workers, AdapterRepo: adapters})
	r.hub = httptest.NewServer(HubRoutes(handler.NewHubHandler(hub, usage, dir),
		handler.NewAdminHandler(hub, dashboard, usage, usecase.NewJoinHiveUsecase(keys, dashboard, nil))))
	t.Cleanup(r.hub.Close)

	for i, name := range []string{"alpha", "beta"} {
		o := &fakeOllama{name: name, installed: slices.Clone(installed)}
		os := httptest.NewServer(o)
		t.Cleanup(os.Close)
		key, err := r.admin.AddWorker(name)
		if err != nil {
			t.Fatal(err)
		}
		h := &host{}
		addr := []string{"100.64.0.1:11500", "100.64.0.2:11500"}[i]
		w := usecase.NewWorkerUsecase(usecase.WorkerConfig{Name: name, Address: addr, Key: key, OllamaURL: os.URL,
			Ollama: repository.NewOllamaRepository(os.URL), Hub: repository.NewHubRepository(r.hub.URL, key, netip.Addr.IsLoopback),
			Host: h, Upstream: repository.NewUpstreamRepository()})
		ws := httptest.NewServer(WorkerRoutes(handler.NewWorkerHandler(w)))
		t.Cleanup(ws.Close)
		to[addr] = ws.URL
		r.workers[name], r.hosts[name], r.servers[name], r.ollamas[name] = w, h, ws, o
	}
	return r
}

func (r *rig) sync(t *testing.T) {
	t.Helper()
	for name, w := range r.workers {
		if err := w.Sync(context.Background()); err != nil && r.hosts[name].exposure == "" {
			t.Fatal(err)
		}
	}
}

func do(t *testing.T, method, url, key, body string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func (r *rig) chat(t *testing.T, model string) (int, string, http.Header) {
	return do(t, "POST", r.hub.URL+"/v1/chat/completions", r.client, `{"model":"`+model+`"}`)
}

func TestEveryEndpointNeedsAKey(t *testing.T) {
	r := newRig(t)
	for _, c := range [][2]string{{"POST", "/v1/chat/completions"}, {"POST", "/v1/embeddings"},
		{"POST", "/v1/systemone"}, {"GET", "/v1/models"}, {"POST", "/hive/checkin"}, {"GET", "/hive/api/v1/overview"}, {"GET", "/hive/download/darwin-arm64"}} {
		for _, key := range []string{"", "wrong"} {
			if code, _, _ := do(t, c[0], r.hub.URL+c[1], key, `{"model":"qwen","name":"alpha"}`); code != 401 {
				t.Errorf("%s %s with key %q: %d", c[0], c[1], key, code)
			}
		}
	}
	// ./hive tells a hub, and one whose worker program takes an https URL, by these.
	_, _, h := do(t, "GET", r.hub.URL+"/hive/download/darwin-arm64", "", "")
	if h.Get("WWW-Authenticate") != `Basic realm="hivellama"` || h.Get("X-Hive-Worker-Https") != "1" {
		t.Errorf("headers of the download without a key: %v", h)
	}
	// The client key opens neither the admin API nor a worker.
	if code, _, _ := do(t, "GET", r.hub.URL+"/hive/api/v1/overview", r.client, ""); code != 401 {
		t.Errorf("overview with client key: %d", code)
	}
	if code, _, _ := do(t, "POST", r.servers["alpha"].URL+"/v1/chat/completions", r.client, `{}`); code != 401 {
		t.Errorf("worker with client key: %d", code)
	}
}

func TestWorkerHidesModelManagement(t *testing.T) {
	r := newRig(t)
	for _, path := range []string{"/api/pull", "/api/delete", "/api/create", "/api/tags"} {
		if code, _, _ := do(t, "POST", r.servers["alpha"].URL+path, "any", `{}`); code != 404 {
			t.Errorf("%s: %d", path, code)
		}
	}
}

func TestPullRouteFailoverAndRevoke(t *testing.T) {
	r := newRig(t)
	r.sync(t) // alpha is told to download embed
	time.Sleep(200 * time.Millisecond)
	r.sync(t)
	r.sync(t)
	time.Sleep(200 * time.Millisecond)

	a := r.ollamas["alpha"]
	a.mu.Lock()
	pulled, warmed := strings.Join(a.pulled, ","), strings.Join(a.warmed, ",")
	a.mu.Unlock()
	if pulled != "embed" { // "huge" does not fit, so it is never downloaded
		t.Fatalf("pulled %q", pulled)
	}
	if warmed != "embed" {
		t.Fatalf("warmed %q", warmed)
	}

	if code, body, h := r.chat(t, "qwen:latest"); code != 200 || h.Get("X-Hive-Worker") != "alpha" {
		t.Fatalf("chat: %d %s %v", code, body, h)
	}
	if code, _, _ := r.chat(t, "nope"); code != 404 {
		t.Errorf("unknown model: %d", code)
	}
	if code, _, _ := r.chat(t, "embed"); code != 400 {
		t.Errorf("wrong type: %d", code)
	}
	if _, body, _ := do(t, "GET", r.hub.URL+"/v1/models", r.client, ""); !strings.Contains(body, `"embed"`) || strings.Contains(body, `"huge"`) {
		t.Errorf("models: %s", body)
	}

	r.servers["alpha"].Close()
	if code, body, h := r.chat(t, "qwen"); code != 200 || h.Get("X-Hive-Worker") != "beta" {
		t.Fatalf("failover: %d %s", code, body)
	}
	if err := r.admin.RemoveWorker("beta"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := r.chat(t, "qwen"); code != 503 {
		t.Errorf("after revoking beta: %d", code)
	}
}

func TestDrainAndExposedOllama(t *testing.T) {
	r := newRig(t)
	r.sync(t)
	if err := r.workers["alpha"].Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, h := r.chat(t, "qwen"); h.Get("X-Hive-Worker") != "beta" {
		t.Error("draining worker was used")
	}
	r.hosts["beta"].exposure = "it listens on 0.0.0.0"
	r.sync(t)
	r.workers["alpha"].Drain(context.Background())
	if code, _, _ := r.chat(t, "qwen"); code != 503 {
		t.Errorf("exposed worker still served: %d", code)
	}
}

func TestCheckinRejectsNonTailnetAddress(t *testing.T) {
	r := newRig(t)
	key, _ := r.admin.AddWorker("gamma")
	for _, addr := range []string{"192.168.1.5:11500", "127.0.0.1:11500", "example.com:80", ""} {
		if code, _, _ := do(t, "POST", r.hub.URL+"/hive/checkin", key, `{"name":"gamma","address":"`+addr+`"}`); code != 400 {
			t.Errorf("%q: %d", addr, code)
		}
	}
}

func TestURLChecks(t *testing.T) {
	for _, bad := range []string{"http://0.0.0.0:11434", "http://192.168.1.2:11434", "http://localhost:11434", "https://127.0.0.1:11434"} {
		if _, err := CheckOllamaURL(bad); err == nil {
			t.Errorf("accepted Ollama %s", bad)
		}
	}
	for _, good := range []string{"http://100.64.0.1:11600", "https://100.64.0.1:11600", "https://100.127.255.254"} {
		if err := CheckHubURL(context.Background(), good); err != nil {
			t.Errorf("refused hub %s: %v", good, err)
		}
	}
	for _, bad := range []string{"http://127.0.0.1:11600", "http://8.8.8.8:11600", "https://127.0.0.1", "https://8.8.8.8:11600",
		"https://100.128.0.1", "https://192.168.1.2", "https://[::ffff:8.8.8.8]", "https://[2001:db8::1]", "https://[fd7a:115c:a1e0::1]",
		"https://100.64.0.1@8.8.8.8", "https://me:pw@100.64.0.1", "https://100.64.0.1/hub", "https://100.64.0.1?a=b", "https://100.64.0.1#a",
		"ftp://100.64.0.1", "100.64.0.1:11600", "https://", ""} {
		if CheckHubURL(context.Background(), bad) == nil {
			t.Errorf("accepted hub %s", bad)
		}
	}
	if !repository.ServesPort(`{"TCP":{"11434":{"TCPForward":"localhost:11434"}}}`, "11434") ||
		repository.ServesPort(`{"TCPForward":"localhost:114340"}`, "11434") {
		t.Error("ServesPort")
	}
}

func TestWorkerEnforcesItsLimits(t *testing.T) {
	r := newRig(t)
	blocked := make(chan struct{})
	release := make(chan struct{})
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/version":
			io.WriteString(w, `{}`)
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"small:latest","size":1000},{"name":"big:latest","size":9000}]}`)
		case "/api/ps", "/api/show":
			io.WriteString(w, `{}`)
		default:
			blocked <- struct{}{}
			<-release
		}
	}))
	defer ollama.Close()
	key, _ := r.admin.AddWorker("gamma")
	w := usecase.NewWorkerUsecase(usecase.WorkerConfig{Name: "gamma", Address: "100.64.0.3:11500", Key: key, OllamaURL: ollama.URL,
		Limits: entity.Limits{MaxMemoryBytes: 5000, MaxParallel: 1},
		Ollama: repository.NewOllamaRepository(ollama.URL), Hub: repository.NewHubRepository(r.hub.URL, key, netip.Addr.IsLoopback),
		Host: &host{}, Upstream: repository.NewUpstreamRepository()})
	if err := w.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	ws := httptest.NewServer(WorkerRoutes(handler.NewWorkerHandler(w)))
	defer ws.Close()
	call := func(model string) int {
		code, _, _ := do(t, "POST", ws.URL+"/v1/chat/completions", key, `{"model":"`+model+`"}`)
		return code
	}
	if code := call("big"); code != 404 {
		t.Errorf("model over the memory limit: %d", code)
	}
	if code := call("absent"); code != 404 {
		t.Errorf("model that isn't installed: %d", code)
	}
	first := make(chan int)
	go func() { first <- call("small") }()
	<-blocked
	if code := call("small"); code != 429 {
		t.Errorf("second request at once: %d", code)
	}
	close(release)
	if code := <-first; code != 200 {
		t.Errorf("first request: %d", code)
	}
}

func TestDownloadChecksChecksum(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "tampered") }))
	defer s.Close()
	path := filepath.Join(t.TempDir(), "f")
	if err := repository.Download(context.Background(), s.URL, path, strings.Repeat("0", 64), time.Minute, func(uint64, uint64) {}); err == nil {
		t.Fatal("accepted a wrong checksum")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("kept the bad file")
	}
}

func TestWorkerDeletesUnassignedModels(t *testing.T) {
	cases := []struct {
		name  string
		owns  bool
		after time.Duration
		keep  []string
		want  []string
	}{
		{"unassigned", true, 0, []string{"qwen", "huge"}, []string{"old:latest"}},
		{"nothing assigned", true, 0, []string{}, []string{"qwen:latest", "huge:latest", "old:latest"}},
		{"not yet due", true, time.Hour, []string{}, nil},
		{"never", true, -1, []string{}, nil},
		{"someone else's Ollama", false, 0, []string{}, nil},
		{"older hub", true, 0, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := &fakeOllama{installed: []string{"qwen", "huge", "old"}}
			s := httptest.NewServer(o)
			defer s.Close()
			w := usecase.NewWorkerUsecase(usecase.WorkerConfig{Name: "alpha", OwnsOllama: c.owns, KeepUnused: c.after,
				Ollama: repository.NewOllamaRepository(s.URL), Hub: fixedHub{Keep: c.keep}, Host: &host{}})
			if err := w.Sync(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(o.deleted, c.want) {
				t.Errorf("deleted %v, want %v", o.deleted, c.want)
			}
		})
	}
}

// The hub lists a model too big for the worker in Keep, so it is not deleted.
func TestHubKeepsAssignedModelsThatDoNotFit(t *testing.T) {
	r := newRig(t)
	o := r.ollamas["alpha"]
	o.installed = append(o.installed, "huge", "old")
	w := r.workers["alpha"].(*usecase.WorkerUsecaseImpl)
	w.OwnsOllama = true
	r.sync(t)
	o.mu.Lock()
	defer o.mu.Unlock()
	if !slices.Equal(o.deleted, []string{"old:latest"}) {
		t.Errorf("deleted %v", o.deleted)
	}
}

type fixedHub entity.CheckinReply

func (h fixedHub) Checkin(context.Context, entity.Report) (entity.CheckinReply, error) {
	return entity.CheckinReply(h), nil
}
