package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/william-dwe/hivellama/internal/entity"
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
