package entity

import (
	"net/netip"
	"regexp"
	"strings"
	"time"
)

type InstalledModel struct {
	Name string `json:"name"`
	Size uint64 `json:"size"`
}

// LoadedModel is one entry of Ollama's /api/ps. Size is all the memory the
// loaded model takes, SizeVRAM the part of it that is in the GPU's. They are
// signed as in Ollama's API: a negative one must not fail the decoding.
type LoadedModel struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	SizeVRAM int64  `json:"size_vram"`
}

// Report is what a worker sends at each check-in.
type Report struct {
	Name          string            `json:"name"`
	Address       string            `json:"address"` // tailnet ip:port
	RAMBytes      uint64            `json:"ram_bytes"`
	FreeDiskBytes uint64            `json:"free_disk_bytes"`
	OllamaVersion string            `json:"ollama_version"`
	Installed     []InstalledModel  `json:"installed"`
	Loaded        []string          `json:"loaded"`
	Pulling       map[string]string `json:"pulling,omitempty"` // model -> progress or error
	Draining      bool              `json:"draining"`
	Limits

	// Version is the worker program's; "" from a worker older than 1.3.0.
	Version string `json:"version,omitempty"`

	// FreeDiskUnknown says the 0 in FreeDiskBytes is a failed reading, not a full disk.
	FreeDiskUnknown bool `json:"free_disk_unknown,omitempty"`

	// MemoryUse is nil from an older worker, or one that cannot read it.
	MemoryUse *MemoryUse `json:"memory_use,omitempty"`

	// TooBig names the models the worker refused to download, as too big for its
	// disk or memory. Pulling has the reason as a failure, which is what an older
	// hub shows.
	TooBig map[string]AssignmentState `json:"too_big,omitempty"`
	// ChecksDisk says the worker compares downloads with its free disk itself: it
	// can read it, and knows that it is the one that holds the models. Then it also
	// knows what is already fetched, which the hub does not.
	ChecksDisk bool `json:"checks_disk,omitempty"`
}

// MemoryWindow is how far back a worker averages its memory use.
const MemoryWindow = 5 * time.Minute

// MemoryUse is the device's memory in use, by everything on it, averaged over
// the last Seconds. That is less than MemoryWindow just after a start.
type MemoryUse struct {
	AveragePercent float64 `json:"average_percent"`
	Seconds        int     `json:"seconds"`

	// ModelsPercent is the part of AveragePercent that loaded models take. It is
	// nil from an older worker, or one whose Ollama does not give the sizes.
	ModelsPercent *float64 `json:"models_percent,omitempty"`
}

// InRAM is how much of the device's memory the loaded model takes. A graphics
// card's memory is not part of it, unless the memory is unified. known is false
// without a size, or with one that cannot be true.
func (m LoadedModel) InRAM(unified bool) (n uint64, known bool) {
	if m.Size <= 0 || m.SizeVRAM < 0 {
		return 0, false
	}
	if unified {
		return uint64(m.Size), true
	}
	return uint64(m.Size - min(m.Size, m.SizeVRAM)), true
}

// Checked is m without anything that cannot be true, or nil. The models are
// never more than all that is in use.
func (m *MemoryUse) Checked() *MemoryUse {
	if !m.Valid() {
		return nil
	}
	c := *m
	if p := c.ModelsPercent; p != nil {
		if *p < 0 {
			c.ModelsPercent = nil
		} else if *p > c.AveragePercent {
			c.ModelsPercent = &c.AveragePercent
		}
	}
	return &c
}

// Valid is false for values that cannot be true: a running device uses some memory.
func (m *MemoryUse) Valid() bool {
	return m != nil && m.AveragePercent > 0 && m.AveragePercent <= 100 && m.Seconds >= 0
}

// Limits is how much a worker's owner is willing to share; 0 means no limit.
// The worker enforces them itself, and reports them so the hub can plan.
type Limits struct {
	MaxMemoryBytes uint64 `json:"max_memory_bytes"` // largest model accepted
	MaxDiskBytes   uint64 `json:"max_disk_bytes"`   // all downloaded models together
	MaxParallel    int    `json:"max_parallel"`     // requests at once
}

// FitsMemory allows a fifth on top of the model's file size for running it.
func FitsMemory(size, limit uint64) bool { return limit == 0 || size+size/5 <= limit }

// PullFailed starts the text in Report.Pulling of a download that failed.
const PullFailed = "failed: "

type Assignment struct {
	Name       string    `json:"name"`
	Type       ModelType `json:"type"`
	KeepLoaded bool      `json:"keep_loaded"`
	// Since changes when the model is assigned anew. 0 if that was before the hub
	// started, or the hub is an older one.
	Since int64 `json:"since,omitempty"`
}

type CheckinReply struct {
	Models []Assignment `json:"models"`
	// Keep is every model assigned to the worker, including ones that don't fit
	// it right now. Nil means an older hub, and the worker then deletes nothing.
	Keep []string `json:"keep"`
}

type Worker struct {
	Report
	LastSeen time.Time
}

// OfflineAfter is three missed check-ins.
const (
	CheckinInterval = 10 * time.Second
	OfflineAfter    = 3 * CheckinInterval
)

func (w Worker) Online(now time.Time) bool {
	return !w.Draining && now.Sub(w.LastSeen) <= OfflineAfter
}

func (w Worker) InstalledSize(model string) (uint64, bool) {
	for _, m := range w.Installed {
		if CanonicalName(m.Name) == CanonicalName(model) {
			return m.Size, true
		}
	}
	return 0, false
}

// UsedDisk is what the downloaded models take.
func (w Worker) UsedDisk() (n uint64) {
	for _, m := range w.Installed {
		n += m.Size
	}
	return n
}

// Downloading is true while a download runs. What it has fetched is gone from the
// free disk, but not yet in UsedDisk. Failed ones stay in Pulling with their reason.
func (w Worker) Downloading() bool {
	for _, progress := range w.Pulling {
		if !strings.HasPrefix(progress, PullFailed) {
			return true
		}
	}
	return false
}

func (w Worker) HasLoaded(model string) bool {
	for _, n := range w.Loaded {
		if CanonicalName(n) == CanonicalName(model) {
			return true
		}
	}
	return false
}

// JoinLifetime is how long a device may wait to be approved and collect its key.
const JoinLifetime = 10 * time.Minute

// PendingWorker is a device that has asked to become a worker and is not yet one.
type PendingWorker struct {
	Code    string    `json:"code"` // names it on the dashboard; fetches nothing
	Name    string    `json:"name"`
	Address string    `json:"address"` // where it asked from
	Expires time.Time `json:"expires_at"`
	// Replaces: a worker of that name exists, and approving ends its key.
	Replaces bool `json:"replaces"`
	Approved bool `json:"approved"`
}

var workerName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func ValidWorkerName(name string) bool { return workerName.MatchString(name) }

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// IsTailnet reports whether addr is a Tailscale IPv4 address.
func IsTailnet(addr netip.Addr) bool { return tailnet.Contains(addr.Unmap()) }
