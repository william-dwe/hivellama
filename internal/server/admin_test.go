package server

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type adminRig struct {
	t                                 *testing.T
	url, admin, viewer, client, alpha string
	dir                               string
	clock                             time.Time
	keys                              *repository.KeyRepositoryImpl
}

// newAdminRig starts a hub with worker alpha added but not yet checked in.
func newAdminRig(t *testing.T, trusted ...netip.Prefix) *adminRig {
	t.Helper()
	r := &adminRig{t: t, dir: t.TempDir(), clock: time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)}
	seed := filepath.Join(r.dir, "hive.yaml")
	if err := os.WriteFile(seed, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := repository.NewConfigRepository(filepath.Join(r.dir, "models.yaml"), seed)
	if err != nil {
		t.Fatal(err)
	}
	r.keys = repository.NewKeyRepository(filepath.Join(r.dir, "keys.json"))
	admin := usecase.NewCredentialUsecase(r.keys)
	if err := admin.Init(); err != nil {
		t.Fatal(err)
	}
	r.admin, _ = admin.AdminKey()
	r.viewer, _ = admin.ViewerKey()
	r.client, _ = admin.ClientKey()
	r.alpha, _ = admin.AddWorker("alpha")
	workers := repository.NewWorkerRepository()
	now := func() time.Time { return r.clock }
	adapters := file_repository.NewAdapterRepository(filepath.Join(r.dir, "adapters.json"))
	settings := file_repository.NewSettingsRepository(filepath.Join(r.dir, "settings.json"))
	routing := file_repository.NewRoutingRepository(filepath.Join(r.dir, "routing.json"))
	usage := usecase.NewUsageUsecase(file_repository.NewUsageRepository(filepath.Join(r.dir, "usage.json")), settings, now)
	hub := usecase.NewHubUsecase(usecase.HubConfig{Keys: r.keys, Config: cfg, Workers: workers,
		Upstream: repository.NewUpstreamRepository(), Adapters: adapters, Routing: routing, Now: now})
	dashboard := usecase.NewDashboardUsecase(usecase.DashboardConfig{Keys: r.keys, Config: cfg, Workers: workers, AdapterRepo: adapters, SettingsRepo: settings, RoutingRepo: routing, Now: now})
	s := httptest.NewServer(HubRoutes(handler.NewHubHandler(hub, usage, r.dir), handler.NewAdminHandler(hub, dashboard, usage, usecase.NewJoinHiveUsecase(r.keys, dashboard, now), trusted...)))
	t.Cleanup(s.Close)
	r.url = s.URL
	return r
}

func (r *adminRig) call(method, path, key, rev, body string) (int, string) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.url+"/hive/api/v1"+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if rev != "" {
		req.Header.Set("If-Match", rev)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// want checks the status and, for errors, the stable code.
func (r *adminRig) want(status int, code, method, path, key, rev, body string) string {
	r.t.Helper()
	got, reply := r.call(method, path, key, rev, body)
	if got != status || code != "" && !strings.Contains(reply, `"code":"`+code+`"`) {
		r.t.Errorf("%s %s %s: got %d %s, want %d %s", method, path, body, got, reply, status, code)
	}
	return reply
}

func (r *adminRig) overview() (o entity.Overview) {
	r.t.Helper()
	if err := json.Unmarshal([]byte(r.want(200, "", "GET", "/overview", r.admin, "", "")), &o); err != nil {
		r.t.Fatal(err)
	}
	return o
}

func (r *adminRig) checkin(report string) {
	r.t.Helper()
	if code, body, _ := do(r.t, "POST", r.url+"/hive/checkin", r.alpha, report); code != 200 {
		r.t.Fatalf("check-in: %d %s", code, body)
	}
}

func TestAPIKeys(t *testing.T) {
	r := newAdminRig(t)
	writes := [][2]string{{"POST", "/workers"}, {"POST", "/workers/alpha/key"}, {"DELETE", "/workers/alpha"},
		{"PUT", "/models"}, {"DELETE", "/models?name=qwen"}}
	for _, c := range writes {
		r.want(403, "read_only_key", c[0], c[1], r.viewer, "x", `{}`)
		for _, key := range []string{"", r.client, r.alpha} {
			r.clock = r.clock.Add(time.Minute) // stay clear of the rate limit
			r.want(401, "unauthorized", c[0], c[1], key, "x", `{}`)
		}
	}
	r.want(200, "", "GET", "/overview", r.viewer, "", "")
	r.want(200, "", "GET", "/overview", r.admin, "", "")
	for _, key := range []string{"", r.client, r.alpha} {
		r.clock = r.clock.Add(time.Minute)
		r.want(401, "unauthorized", "GET", "/overview", key, "", "")
	}
	// The viewer key opens nothing else.
	if code, _, _ := do(t, "GET", r.url+"/v1/models", r.viewer, ""); code != 401 {
		t.Errorf("models with the viewer key: %d", code)
	}
}

func TestInitAddsAViewerKeyToAnOldKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte(`{"client":"c","admin":"a","workers":{"alpha":"w"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	keys := repository.NewKeyRepository(path)
	admin := usecase.NewCredentialUsecase(keys)
	if err := admin.Init(); err != nil {
		t.Fatal(err)
	}
	k, err := keys.Load()
	if err != nil || !strings.HasPrefix(k.Viewer, "hive_") || k.Client != "c" || k.Admin != "a" || k.Workers["alpha"] != "w" {
		t.Errorf("keys: %v %v", k, err)
	}
}

func TestRateLimit(t *testing.T) {
	r := newAdminRig(t)
	for range 20 {
		r.want(401, "unauthorized", "GET", "/overview", "", "", "") // no key is not a guess
	}
	for range 10 {
		r.want(401, "unauthorized", "GET", "/overview", "wrong", "", "")
	}
	r.want(429, "too_many_attempts", "GET", "/overview", "wrong", "", "")
	r.want(429, "too_many_attempts", "GET", "/overview", r.admin, "", "")
	// Inference is not affected.
	if code, _, _ := do(t, "GET", r.url+"/v1/models", r.client, ""); code != 200 {
		t.Errorf("models while blocked: %d", code)
	}
	r.clock = r.clock.Add(time.Minute)
	r.want(200, "", "GET", "/overview", r.admin, "", "")
}

// A change to hive.yaml beats what was done through the API, and nothing else does.
func TestHiveYAMLOverridesAPIChanges(t *testing.T) {
	r := newAdminRig(t)
	o := r.overview()
	if o.DiffersFromFile {
		t.Fatal("differs right after seeding")
	}
	var reply struct{ Revision string }
	json.Unmarshal([]byte(r.want(200, "", "PUT", "/models", r.admin, o.Revision, `{"name":"mine","type":"chat","workers":["alpha"]}`)), &reply)
	if !r.overview().DiffersFromFile {
		t.Error("API change not reported")
	}
	rewrite(t, filepath.Join(r.dir, "hive.yaml"), "models:\n  theirs: { type: chat, workers: [alpha] }\n")
	// The revision the page holds is stale even before anything reads the list.
	r.want(412, "stale_revision", "PUT", "/models", r.admin, reply.Revision, `{"name":"late","type":"chat"}`)
	o = r.overview()
	if o.DiffersFromFile || len(o.Models) != 1 || o.Models[0].Name != "theirs" || o.Revision == reply.Revision {
		t.Errorf("after editing hive.yaml: %+v", o)
	}
}

func TestWorkerAddRotateRevoke(t *testing.T) {
	r := newAdminRig(t)
	// A worker that never checked in has only a name and a state.
	if body := r.want(200, "", "GET", "/overview", r.admin, "", ""); !strings.Contains(body, `"workers":[{"name":"alpha","state":"never_seen"}]`) {
		t.Errorf("never seen: %s", body)
	}
	var added struct{ Name, Key string }
	json.Unmarshal([]byte(r.want(201, "", "POST", "/workers", r.admin, "", `{"name":"office-mac"}`)), &added)
	if added.Name != "office-mac" || added.Key == "" {
		t.Fatalf("added: %+v", added)
	}
	r.want(409, "worker_exists", "POST", "/workers", r.admin, "", `{"name":"office-mac"}`)
	for _, body := range []string{`{"name":"Bad Name"}`, `{"name":""}`, `nonsense`, `{"name":"a","x":1}`} {
		r.want(400, "invalid_name", "POST", "/workers", r.admin, "", body)
	}
	r.want(404, "unknown_worker", "POST", "/workers/nobody/key", r.admin, "", "")
	r.want(404, "unknown_worker", "DELETE", "/workers/nobody", r.admin, "", "")

	old := r.alpha
	json.Unmarshal([]byte(r.want(200, "", "POST", "/workers/alpha/key", r.admin, "", "")), &added)
	report := `{"name":"alpha","address":"100.64.0.1:11500"}`
	if code, _, _ := do(t, "POST", r.url+"/hive/checkin", old, report); code != 401 {
		t.Errorf("old key after rotating: %d", code)
	}
	r.alpha = added.Key
	r.checkin(report)

	rev := r.overview().Revision
	r.want(204, "", "DELETE", "/workers/alpha", r.admin, "", "")
	if code, _, _ := do(t, "POST", r.url+"/hive/checkin", r.alpha, report); code != 401 {
		t.Errorf("revoked key: %d", code)
	}
	o := r.overview()
	if o.Revision == rev || len(o.Workers) != 1 {
		t.Errorf("after revoking: %+v", o)
	}
	for _, m := range o.Models {
		for _, w := range m.Workers {
			if w == "alpha" {
				t.Errorf("%s still has alpha", m.Name)
			}
		}
	}
}

func TestModelChanges(t *testing.T) {
	r := newAdminRig(t)
	rev := r.overview().Revision
	model := `{"name":"hf.co/org/coder:30b","type":"chat","workers":["alpha"],"keep_loaded":true,"size_gb":19}`

	r.want(428, "revision_required", "PUT", "/models", r.admin, "", model)
	r.want(428, "revision_required", "DELETE", "/models?name=qwen", r.admin, "", "")
	r.want(412, "stale_revision", "PUT", "/models", r.admin, "old", model)
	r.want(412, "stale_revision", "DELETE", "/models?name=qwen", r.admin, "old", "")
	for _, bad := range []string{
		`{"name":"","type":"chat"}`, `{"name":"a b","type":"chat"}`, `{"name":"a:","type":"chat"}`,
		`{"name":"a","type":"rerank"}`, `{"name":"a"}`, `{"name":"a","type":"chat","size_gb":-1}`,
		`{"name":"a","type":"chat","workers":["alpha","alpha"]}`, `{"name":"a","type":"chat","extra":1}`, `[]`, `{} {}`,
	} {
		r.want(400, "invalid_model", "PUT", "/models", r.admin, rev, bad)
	}
	r.want(404, "unknown_worker", "PUT", "/models", r.admin, rev, `{"name":"a","type":"chat","workers":["nobody"]}`)
	r.want(404, "unknown_model", "DELETE", "/models?name=nobody", r.admin, rev, "")
	if r.overview().Revision != rev {
		t.Fatal("a refused change changed the models")
	}

	var reply struct{ Revision string }
	json.Unmarshal([]byte(r.want(200, "", "PUT", "/models", r.admin, `"`+rev+`"`, model)), &reply)
	if reply.Revision == "" || reply.Revision == rev || r.overview().Revision != reply.Revision {
		t.Fatalf("revision: %q after %q", reply.Revision, rev)
	}
	r.want(412, "stale_revision", "PUT", "/models", r.admin, rev, model)

	// Replacing matches Ollama's implicit tag, and does not add a second entry.
	rev = reply.Revision
	json.Unmarshal([]byte(r.want(200, "", "PUT", "/models", r.admin, rev, `{"name":"qwen:latest","type":"chat","workers":[]}`)), &reply)
	r.want(204, "", "DELETE", "/models?name=hf.co%2Forg%2Fcoder%3A30b", r.admin, reply.Revision, "")
	var names []string
	for _, m := range r.overview().Models {
		names = append(names, m.Name)
	}
	if got := strings.Join(names, " "); got != "embed huge qwen:latest" {
		t.Errorf("models: %s", got)
	}

	path := filepath.Join(r.dir, "models.yaml")
	b, _ := os.ReadFile(path)
	saved, err := repository.ParseConfig(b)
	if err != nil || len(saved) != 3 {
		t.Fatalf("saved file: %v %s", err, b)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestOverviewStates(t *testing.T) {
	r := newAdminRig(t)
	rev := r.overview().Revision
	for _, m := range []string{"ready", "pulling", "broken", "waiting", "nodisk"} {
		size := "0"
		if m == "nodisk" {
			size = "20"
		}
		_, body := r.call("PUT", "/models", r.admin, rev,
			`{"name":"`+m+`","type":"chat","workers":["alpha"],"size_gb":`+size+`}`)
		var reply struct{ Revision string }
		json.Unmarshal([]byte(body), &reply)
		rev = reply.Revision
	}
	r.checkin(`{"name":"alpha","address":"100.64.0.1:11500","ollama_version":"0.40.26","ram_bytes":48000000000,
		"free_disk_bytes":10000000000,"max_parallel":2,"installed":[{"name":"qwen:latest","size":1000},{"name":"ready:latest","size":1000}],
		"loaded":["qwen:latest"],"pulling":{"pulling":"pulling 40%","broken":"failed: no such model"}}`)

	states := func() map[string]string {
		got := map[string]string{}
		for _, m := range r.overview().Models {
			for _, a := range m.Assignments {
				if a.Worker == "alpha" {
					got[m.Name] = string(a.State) + "|" + a.Detail
				}
			}
		}
		return got
	}
	want := map[string]string{"qwen": "loaded|", "ready": "ready|", "pulling": "downloading|pulling 40%",
		"broken": "failed|no such model", "waiting": "pending|", "nodisk": "too_big_disk|needs 20.0 GB, but only 10.0 GB is free",
		"huge": "too_big_memory|", "embed": "pending|"}
	got := states()
	for name, state := range want {
		if got[name] != state {
			t.Errorf("%s: %q, want %q", name, got[name], state)
		}
	}
	o := r.overview()
	w := o.Workers[0]
	if w.State != "online" || w.RAMBytes != 48e9 || w.Limits.MaxParallel != 2 || len(w.Installed) != 2 || !w.LastSeen.Equal(r.clock) {
		t.Errorf("worker: %+v %+v", w, w.WorkerDetails)
	}
	for _, m := range o.Models {
		if m.Available != (m.Name == "qwen" || m.Name == "ready") {
			t.Errorf("%s available: %v", m.Name, m.Available)
		}
	}

	// Draining keeps what was known about the worker.
	r.checkin(`{"name":"alpha","address":"100.64.0.1:11500","draining":true}`)
	if w := r.overview().Workers[0]; w.State != "draining" || w.RAMBytes != 48e9 {
		t.Errorf("draining: %+v %+v", w, w.WorkerDetails)
	}
	if got := states()["qwen"]; got != "worker_offline|" {
		t.Errorf("draining assignment: %q", got)
	}
	r.clock = r.clock.Add(entity.OfflineAfter + time.Second)
	if w := r.overview().Workers[0]; w.State != "offline" {
		t.Errorf("offline: %s", w.State)
	}
}

// React renders text safely; these are the ways around that.
func TestDashboardSourceNeverParsesHTML(t *testing.T) {
	found := 0
	err := filepath.WalkDir("../../web/src", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		found++
		for _, bad := range []string{"dangerouslySetInnerHTML", "innerHTML", "insertAdjacentHTML", "document.write", "eval("} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s uses %s", path, bad)
			}
		}
		return nil
	})
	if err != nil || found == 0 {
		t.Fatal("no dashboard source", err)
	}
}

func TestDashboard(t *testing.T) {
	r := newAdminRig(t)
	for path, kind := range map[string]string{"/dashboard": "text/html", "/status": "text/html"} {
		code, body, h := do(t, "GET", r.url+path, "", "")
		if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), kind) ||
			!strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'self'") {
			t.Errorf("%s: %d %v", path, code, h)
		}
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "style=\"", "onclick="} {
			if strings.Contains(body, bad) {
				t.Errorf("%s contains %s", path, bad)
			}
		}
	}
	for _, path := range []string{"/dashboard/nothing", "/dashboard/..%2Fadmin_handler.go"} {
		if code, _, _ := do(t, "GET", r.url+path, "", ""); code != 404 && code != 400 {
			t.Errorf("%s: %d", path, code)
		}
	}
}
