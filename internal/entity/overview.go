package entity

import "time"

type WorkerState string

const (
	WorkerOnline    WorkerState = "online"
	WorkerDraining  WorkerState = "draining"
	WorkerOffline   WorkerState = "offline"
	WorkerNeverSeen WorkerState = "never_seen"
)

type AssignmentState string

const (
	AssignmentLoaded        AssignmentState = "loaded"
	AssignmentReady         AssignmentState = "ready"
	AssignmentDownloading   AssignmentState = "downloading"
	AssignmentFailed        AssignmentState = "failed"
	AssignmentTooBigMemory  AssignmentState = "too_big_memory"
	AssignmentTooBigDisk    AssignmentState = "too_big_disk"
	AssignmentPending       AssignmentState = "pending"
	AssignmentWorkerOffline AssignmentState = "worker_offline"
)

// Overview is the reply of GET /hive/api/v1/overview; see docs/ADMIN.md.
type Overview struct {
	Version  string `json:"version"` // the hub's
	Revision string `json:"revision"`
	// DiffersFromFile means the next change to hive.yaml will discard something.
	DiffersFromFile bool `json:"differs_from_file"`
	// RoutingDamaged means routing.json cannot be read, so no model has a setting.
	RoutingDamaged bool         `json:"routing_damaged"`
	Workers        []WorkerView `json:"workers"`
	Models         []ModelView  `json:"models"`
}

type WorkerView struct {
	Name  string      `json:"name"`
	State WorkerState `json:"state"`
	*WorkerDetails
}

// WorkerDetails is left out for a worker that has never checked in.
type WorkerDetails struct {
	LastSeen      time.Time        `json:"last_seen"`
	Address       string           `json:"address"`
	Version       string           `json:"version,omitempty"` // "" from an older worker
	OllamaVersion string           `json:"ollama_version"`
	RAMBytes      uint64           `json:"ram_bytes"`
	FreeDiskBytes uint64           `json:"free_disk_bytes"`
	Limits        Limits           `json:"limits"`
	Installed     []InstalledModel `json:"installed"`
	Loaded        []string         `json:"loaded"`

	FreeDiskUnknown bool `json:"free_disk_unknown,omitempty"`

	// Downloading: free disk already lacks a partial model that Installed does not show.
	Downloading bool `json:"downloading"`

	MemoryUse *MemoryUse `json:"memory_use,omitempty"`
	// InFlight is how many requests this hub has with the worker right now.
	InFlight int `json:"in_flight"`
}

type ModelView struct {
	Name        string           `json:"name"`
	Type        ModelType        `json:"type"`
	KeepLoaded  bool             `json:"keep_loaded"`
	SizeGB      float64          `json:"size_gb"`
	Workers     []string         `json:"workers"`
	Available   bool             `json:"available"`
	Assignments []AssignmentView `json:"assignments"`
	// Routing is null while the model uses the default.
	Routing *Routing `json:"routing"`
	// Details is left out until a worker that has the model was asked.
	Details *ModelDetails `json:"details,omitempty"`
}

type AssignmentView struct {
	Worker string          `json:"worker"`
	State  AssignmentState `json:"state"`
	Detail string          `json:"detail"`
}
