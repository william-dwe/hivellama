package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/william-dwe/hivellama/internal/entity"
)

func TestWorkerReportsItsVersion(t *testing.T) {
	r := newRig(t)
	r.sync(t)
	key, _ := r.admin.ViewerKey()
	_, body, _ := do(t, "GET", r.hub.URL+"/hive/api/v1/overview", key, "")
	var o entity.Overview
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatal(err)
	}
	if o.Version == "" || o.Workers[0].Version != o.Version {
		t.Errorf("hub %q, worker %q", o.Version, o.Workers[0].Version)
	}
}

func TestOverviewShowsAWorkersVersionOnlyWhenReported(t *testing.T) {
	r := newAdminRig(t)
	r.checkin(device + `,"version":"1.2.9"}`)
	if got := r.overview().Workers[0].Version; got != "1.2.9" {
		t.Fatalf("got %q", got)
	}
	// Draining keeps what was known, like every other value.
	r.checkin(`{"name":"alpha","address":"100.64.0.1:11500","draining":true}`)
	if got := r.overview().Workers[0].Version; got != "1.2.9" {
		t.Errorf("while draining: %q", got)
	}
	// An older worker sends none. It works as before, and nothing is made up.
	r.checkin(device + `}`)
	var raw struct{ Workers []map[string]any }
	if err := json.Unmarshal([]byte(r.want(200, "", "GET", "/overview", r.admin, "", "")), &raw); err != nil {
		t.Fatal(err)
	}
	if v, ok := raw.Workers[0]["version"]; ok || raw.Workers[0]["state"] != "online" {
		t.Errorf("version %v of %v", v, raw.Workers[0])
	}
}

func TestAnOlderHubIgnoresTheVersion(t *testing.T) {
	m := newMemoryRig(t)
	m.after(0, 50)
	if !strings.Contains(string(m.sent), `"version":"`+entity.Version+`"`) {
		t.Fatalf("sent %s", m.sent)
	}
	var old oldReport
	if err := json.Unmarshal(m.sent, &old); err != nil || old.Name != "alpha" || old.OllamaVersion == "" {
		t.Errorf("%v: got %+v", err, old)
	}
}
