package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// revision identifies the model assignments, and survives a restart.
func revision(models []entity.Model) string {
	b, _ := json.Marshal(models) // plain values: cannot fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func (u *HubUsecaseImpl) Overview() (entity.Overview, error) {
	keys, err := u.Keys.Load()
	if err != nil {
		return entity.Overview{}, err
	}
	models := u.Config.Models()
	o := entity.Overview{
		Version: entity.Version, Revision: revision(models), DiffersFromFile: u.Config.DiffersFromSeed(models),
		Workers: []entity.WorkerView{}, Models: []entity.ModelView{},
	}
	settings, damaged := u.routing()
	o.RoutingDamaged = damaged
	now := u.Now()
	seen := map[string]entity.Worker{}
	for _, w := range u.Workers.List() {
		seen[w.Name] = w
	}
	u.mu.Lock()
	running := maps.Clone(u.inFlight)
	u.mu.Unlock()
	// Keys say which workers exist: a revoked one is gone at once.
	for _, name := range slices.Sorted(maps.Keys(keys.Workers)) {
		w, ok := seen[name]
		if !ok {
			o.Workers = append(o.Workers, entity.WorkerView{Name: name, State: entity.WorkerNeverSeen})
			continue
		}
		use := w.MemoryUse
		if !use.Valid() {
			use = nil
		}
		o.Workers = append(o.Workers, entity.WorkerView{Name: name, State: state(w, now), WorkerDetails: &entity.WorkerDetails{
			LastSeen: w.LastSeen.UTC().Truncate(time.Second), Address: w.Address, Version: w.Version, OllamaVersion: w.OllamaVersion,
			RAMBytes: w.RAMBytes, FreeDiskBytes: w.FreeDiskBytes, FreeDiskUnknown: w.FreeDiskUnknown, Limits: w.Limits,
			MemoryUse: use, Downloading: w.Downloading(),
			Installed: append([]entity.InstalledModel{}, w.Installed...), Loaded: append([]string{}, w.Loaded...),
			InFlight: running[name],
		}})
	}
	for _, m := range models {
		v := entity.ModelView{
			Name: m.Name, Type: m.Type, KeepLoaded: m.KeepLoaded, SizeGB: m.SizeGB,
			Workers: append([]string{}, m.Workers...), Available: len(u.candidates(m)) > 0,
			Assignments: []entity.AssignmentView{},
		}
		if s, ok := settings[entity.CanonicalName(m.Name)]; ok {
			v.Routing = &entity.Routing{Mode: s.Mode, Workers: append([]string{}, s.Workers...)}
		}
		for _, name := range m.Workers {
			a := entity.AssignmentView{Worker: name, State: entity.AssignmentWorkerOffline}
			if w, ok := seen[name]; ok && keys.Workers[name] != "" && w.Online(now) {
				a.State, a.Detail = u.assignment(m, w)
			}
			v.Assignments = append(v.Assignments, a)
		}
		// Asked in the background: the page never waits for a worker.
		known, ask := u.details(m)
		if v.Details = known; ask != nil {
			go ask(context.Background())
		}
		o.Models = append(o.Models, v)
	}
	return o, nil
}

func state(w entity.Worker, now time.Time) entity.WorkerState {
	switch {
	case w.Online(now):
		return entity.WorkerOnline
	case w.Draining && now.Sub(w.LastSeen) <= entity.OfflineAfter:
		return entity.WorkerDraining
	}
	return entity.WorkerOffline
}

// assignment is how far an online worker has got with a model.
func (u *HubUsecaseImpl) assignment(m entity.Model, w entity.Worker) (entity.AssignmentState, string) {
	why, words := u.misfit(m, w)
	if _, installed := w.InstalledSize(m.Name); installed {
		switch {
		case why != fits:
			return why, words
		case w.HasLoaded(m.Name):
			return entity.AssignmentLoaded, ""
		}
		return entity.AssignmentReady, ""
	}
	progress, failed, refused := "", "", fits
	for name, p := range w.Pulling {
		if entity.CanonicalName(name) != entity.CanonicalName(m.Name) {
			continue
		}
		if reason, ok := strings.CutPrefix(p, entity.PullFailed); ok {
			failed, refused = reason, w.TooBig[name]
		} else {
			progress = p
		}
	}
	switch {
	// A running download takes disk space itself, so it outranks the disk check.
	case progress != "":
		return entity.AssignmentDownloading, progress
	// The worker knows the real size, and what is already fetched of it.
	case refused == entity.AssignmentTooBigDisk, refused == entity.AssignmentTooBigMemory:
		return refused, failed
	case why != fits:
		return why, words
	case failed != "":
		return entity.AssignmentFailed, failed
	}
	return entity.AssignmentPending, ""
}
