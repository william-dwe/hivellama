package server

import (
	"fmt"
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

func TestHubLeavesTheFreeDiskToAWorkerThatChecksIt(t *testing.T) {
	r := newAdminRig(t)
	r.addModel("sized", "6")
	const older = "too_big_disk|needs 6.0 GB, but only 5.9 GB is free"
	for extra, want := range map[string]string{
		`"free_disk_bytes":5990000000}`:                                                                   older,
		`"free_disk_bytes":6000000000}`:                                                                   "pending|",
		`"free_disk_bytes":5990000000,"checks_disk":true}`:                                                "pending|", // part of it may be there
		`"free_disk_bytes":0,"free_disk_unknown":true}`:                                                   "too_big_disk|the worker could not read its free disk space",
		`"free_disk_bytes":99000000000,"checks_disk":true,"installed":[{"name":"x","size":45000000000}]}`: "too_big_disk|needs 6.0 GB, but only 5.0 GB is left of this worker's 50.0 GB for models",
		`"free_disk_bytes":1,"installed":[{"name":"sized","size":1000}]}`:                                 "ready|", // routing does not look at the disk
	} {
		r.checkin(device + "," + extra)
		if got := r.assignment("sized"); got != want {
			t.Errorf("%s: %q, want %q", extra, got, want)
		}
	}
}

// A worker that does not say it checks its disk, because it is an older one or
// does not know the folder, gets exactly the check there was before: size_gb
// against the free disk and the allowance, without a reserve.
func TestHubChecksAsBeforeForAWorkerThatDoesNot(t *testing.T) {
	r := newAdminRig(t)
	r.addModel("sized", "6")
	const size, limit = 6000000000, 50000000000 // the limit is in device
	for _, free := range []uint64{0, 1, size - 1, size, size + 1, 2 * size} {
		for _, used := range []uint64{0, limit - size, limit - size + 1, limit} {
			for _, unknown := range []bool{false, true} {
				if unknown && free > 0 { // a worker sends 0 with it
					continue
				}
				r.checkin(fmt.Sprintf(`%s,"free_disk_bytes":%d,"free_disk_unknown":%v,"installed":[{"name":"x","size":%d}]}`, device, free, unknown, used))
				refused := size > free || used+size > limit
				if got := r.assignment("sized"); strings.HasPrefix(got, "too_big_disk|") != refused {
					t.Errorf("free %d, used %d: %q, want refused %v", free, used, got, refused)
				}
			}
		}
	}
}
