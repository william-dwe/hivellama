package server

import (
	"strings"
	"testing"
)

// assignment is what the dashboard shows for a model on worker alpha.
func (r *adminRig) assignment(model string) string {
	r.t.Helper()
	for _, m := range r.overview().Models {
		for _, a := range m.Assignments {
			if m.Name == model && a.Worker == "alpha" {
				return string(a.State) + "|" + a.Detail
			}
		}
	}
	return ""
}

func (r *adminRig) addModel(name, sizeGB string) {
	r.t.Helper()
	r.want(200, "", "PUT", "/models", r.admin, r.overview().Revision, `{"name":"`+name+`","type":"chat","workers":["alpha"],"size_gb":`+sizeGB+`}`)
}

func TestOverviewShowsWhyAWorkerRefusedADownload(t *testing.T) {
	r := newAdminRig(t)
	r.addModel("unsized", "0")
	const why = "needs 45.0 GB (40.0 GB to download and 5.0 GB kept free), but only 30.0 GB is free"
	report := device + `,"free_disk_bytes":30000000000,"pulling":{"unsized":"failed: ` + why + `"}`
	for extra, want := range map[string]string{
		`,"too_big":{"unsized":"too_big_disk"}}`:   "too_big_disk|" + why,
		`,"too_big":{"unsized":"too_big_memory"}}`: "too_big_memory|" + why,
		`,"too_big":{"unsized":"ready"}}`:          "failed|" + why, // not a refusal
		`}`:                                        "failed|" + why, // an older worker
	} {
		r.checkin(report + extra)
		if got := r.assignment("unsized"); got != want {
			t.Errorf("%s: %q, want %q", extra, got, want)
		}
	}
	// The worker decides when to try again, so it must keep hearing of the model.
	_, body, _ := do(t, "POST", r.url+"/hive/checkin", r.alpha, report+`,"too_big":{"unsized":"too_big_disk"}}`)
	if models, _, _ := strings.Cut(body, `"keep"`); !strings.Contains(models, `"unsized"`) {
		t.Errorf("reply: %s", body)
	}
}

func TestHubCountsWhatIsAlreadyFetched(t *testing.T) {
	r := newAdminRig(t)
	r.addModel("sized", "6")
	for extra, want := range map[string]string{
		`"free_disk_bytes":8000000000}`:                                   "too_big_disk|needs 11.0 GB (6.0 GB to download and 5.0 GB kept free), but only 8.0 GB is free",
		`"free_disk_bytes":8000000000,"fetched":{"sized":4000000000}}`:    "pending|",
		`"free_disk_bytes":8000000000,"fetched":{"sized":2000000000}}`:    "too_big_disk|needs 9.0 GB (4.0 GB to download and 5.0 GB kept free), but only 8.0 GB is free",
		`"free_disk_bytes":11000000000}`:                                  "pending|",
		`"free_disk_bytes":0,"free_disk_unknown":true}`:                   "too_big_disk|the worker could not read its free disk space",
		`"free_disk_bytes":1,"installed":[{"name":"sized","size":1000}]}`: "ready|", // routing does not look at the disk
	} {
		r.checkin(device + "," + extra)
		if got := r.assignment("sized"); got != want {
			t.Errorf("%s: %q, want %q", extra, got, want)
		}
	}
}
