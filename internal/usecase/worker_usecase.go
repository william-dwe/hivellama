package usecase

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

type WorkerUsecase interface {
	Auth(key string) error
	// Forward sends an allowed request to Ollama; call done after reading it.
	Forward(ctx context.Context, path, model string, body []byte) (res *http.Response, done func(), err error)
	// Show describes a downloaded model.
	Show(ctx context.Context, model string) (entity.ModelDetails, error)
	// Sync checks in once and applies the reply.
	Sync(ctx context.Context) error
	Drain(ctx context.Context) error
	// Wait returns when the download that Sync started has ended. End the
	// context given to Sync first.
	Wait()
}

type WorkerConfig struct {
	Name, Address, Key, OllamaURL, OllamaPort string
	Limits                                    entity.Limits
	// Models the hub no longer assigns are deleted after KeepUnused, but only
	// from an Ollama that belongs to Hivellama alone.
	OwnsOllama bool
	KeepUnused time.Duration // negative: never delete

	Ollama   repository.OllamaRepository
	Hub      repository.HubRepository
	Host     repository.HostRepository
	Upstream repository.UpstreamRepository
	Console  *repository.Console // where downloads show their progress
	Now      func() time.Time    // nil: the clock
}

const (
	warmEvery = time.Minute // client requests reset Ollama's keep-alive
	pullRetry = 5 * time.Minute
)

type WorkerUsecaseImpl struct {
	WorkerConfig
	exposed atomic.Bool
	memory  []memoryReading // only Sync uses it
	located bool            // the disk of the models is known; only Sync uses it
	asked   map[string]bool // which models were asked for it; likewise
	again   bool            // one of them failed to answer; likewise

	mu      sync.Mutex
	pulling map[string]string
	failed  map[string]time.Time
	refused map[string]refusal // not tried again until they fit
	warmed  map[string]time.Time
	busy    bool // one download at a time
	pulls   sync.WaitGroup
	sizes   map[string]uint64
	unused  map[string]time.Time // when each model was first seen unassigned
	active  int
}

func NewWorkerUsecase(c WorkerConfig) *WorkerUsecaseImpl {
	if c.Console == nil {
		c.Console = repository.NewConsole(io.Discard)
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return &WorkerUsecaseImpl{WorkerConfig: c, pulling: map[string]string{}, failed: map[string]time.Time{}, refused: map[string]refusal{}, asked: map[string]bool{}, warmed: map[string]time.Time{}, unused: map[string]time.Time{}}
}

func (u *WorkerUsecaseImpl) Auth(key string) error {
	if !SameKey(key, u.Key) {
		return errorlist.ErrUnauthorized
	}
	return nil
}

func (u *WorkerUsecaseImpl) Forward(ctx context.Context, path, model string, body []byte) (*http.Response, func(), error) {
	if u.exposed.Load() {
		return nil, nil, errorlist.ErrExposed
	}
	release, err := u.admit(model)
	if err != nil {
		return nil, nil, err
	}
	res, err := u.Upstream.Send(ctx, u.OllamaURL, path, "", body)
	if err != nil {
		release()
		return nil, nil, err
	}
	return res, func() { res.Body.Close(); release() }, nil
}

func (u *WorkerUsecaseImpl) Show(ctx context.Context, model string) (entity.ModelDetails, error) {
	u.mu.Lock()
	_, ok := u.sizes[entity.CanonicalName(model)]
	u.mu.Unlock()
	if !ok || u.exposed.Load() {
		return entity.ModelDetails{}, errorlist.ErrOverLimit
	}
	return u.Ollama.Show(ctx, model)
}

// admit applies the owner's limits, whatever the hub asked for.
func (u *WorkerUsecaseImpl) admit(model string) (func(), error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	size, ok := u.sizes[entity.CanonicalName(model)]
	if !ok || !entity.FitsMemory(size, u.Limits.MaxMemoryBytes) {
		return nil, errorlist.ErrOverLimit
	}
	if u.Limits.MaxParallel > 0 && u.active >= u.Limits.MaxParallel {
		return nil, errorlist.ErrBusy
	}
	u.active++
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.active--
	}, nil
}

type memoryReading struct {
	at     time.Time
	used   uint64
	models *uint64 // the part of used that loaded models take; nil: not known
}

// readMemory takes one reading and forgets the ones outside the window. Check-ins
// are not exactly 10 seconds apart, so the window has some slack; without it the
// readings kept would hardly ever cover the full 5 minutes.
func (u *WorkerUsecaseImpl) readMemory(ctx context.Context) {
	// Round drops Go's monotonic clock, which stands still while a Mac sleeps.
	now := u.Now().Round(0)
	u.memory = slices.DeleteFunc(u.memory, func(m memoryReading) bool {
		age := now.Sub(m.at)
		return age < 0 || age > entity.MemoryWindow+entity.CheckinInterval*3/2
	})
	if used, ok := u.Host.MemoryUsedBytes(ctx); ok {
		u.memory = append(u.memory, memoryReading{now, used, u.modelsMemory(ctx, used)})
	}
}

// modelsMemory is the part of used that loaded models take, or nil if Ollama
// does not tell. It is never more than used: on a Mac that leaves out
// file-backed pages, which a loaded model may be made of.
func (u *WorkerUsecaseImpl) modelsMemory(ctx context.Context, used uint64) *uint64 {
	loaded, err := u.Ollama.Loaded(ctx)
	if err != nil {
		return nil
	}
	unified, n := u.Host.UnifiedMemory(), uint64(0)
	for _, m := range loaded {
		size, known := m.InRAM(unified)
		if !known {
			return nil
		}
		n += size
	}
	n = min(n, used)
	return &n
}

// memoryUse averages the readings, or returns nil without any. The models' part
// is left out unless every reading has it, so that both cover the same ones.
func (u *WorkerUsecaseImpl) memoryUse(total uint64) *entity.MemoryUse {
	if len(u.memory) == 0 || total == 0 {
		return nil
	}
	sum, models, split := 0.0, 0.0, 0
	for _, m := range u.memory {
		sum += float64(m.used)
		if m.models != nil {
			models, split = models+float64(*m.models), split+1
		}
	}
	percent := func(bytes float64, readings int) float64 {
		return math.Round(bytes/float64(readings)/float64(total)*1000) / 10
	}
	covered := min(u.Now().Round(0).Sub(u.memory[0].at), entity.MemoryWindow)
	use := &entity.MemoryUse{AveragePercent: percent(sum, len(u.memory)), Seconds: int(covered.Seconds())}
	if split == len(u.memory) {
		p := percent(models, split)
		use.ModelsPercent = &p
	}
	return use
}

func (u *WorkerUsecaseImpl) report(ctx context.Context) (entity.Report, error) {
	r := entity.Report{Version: entity.Version, Name: u.Name, Address: u.Address, RAMBytes: u.Host.RAMBytes(), Limits: u.Limits}
	r.MemoryUse = u.memoryUse(r.RAMBytes)
	var err error
	if r.OllamaVersion, err = u.Ollama.Version(ctx); err != nil {
		return r, err
	}
	if r.Installed, err = u.Ollama.Installed(ctx); err != nil {
		return r, err
	}
	loaded, err := u.Ollama.Loaded(ctx)
	if err != nil {
		return r, err
	}
	r.Loaded = make([]string, 0, len(loaded))
	for _, m := range loaded {
		r.Loaded = append(r.Loaded, m.Name)
	}
	u.locate(ctx, r.Installed)
	free, known := u.Host.FreeDiskBytes()
	r.FreeDiskBytes, r.FreeDiskUnknown, r.ChecksDisk = free, !known, known && !u.Host.GuessesDisk()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sizes = map[string]uint64{}
	for _, m := range r.Installed {
		u.sizes[entity.CanonicalName(m.Name)] = m.Size
	}
	r.Pulling = map[string]string{}
	for k, v := range u.pulling {
		r.Pulling[k] = v
	}
	r.TooBig = map[string]entity.AssignmentState{}
	used := entity.Worker{Report: r}.UsedDisk()
	for model, no := range u.refused {
		now := u.misfit(no.need, used, entity.DiskReserve)
		switch {
		case now.why != "":
			no.misfit = now
			u.refused[model] = no
		case no.freeDisk && !r.ChecksDisk: // one failed reading does not make room
		default: // it fits now
			delete(u.refused, model)
			continue
		}
		r.TooBig[model], r.Pulling[model] = no.state, entity.PullFailed+no.why
	}
	return r, nil
}

// locate asks Ollama where a downloaded model is, to read the free space of the
// right disk. One model each check-in, until one of them tells. After a failed
// answer all get another turn.
func (u *WorkerUsecaseImpl) locate(ctx context.Context, installed []entity.InstalledModel) {
	for _, m := range installed {
		if u.located {
			return
		}
		if u.asked[m.Name] {
			continue
		}
		u.asked[m.Name] = true
		file, err := u.Ollama.ModelFile(ctx, m.Name)
		u.located = err == nil && u.Host.LocateModels(file)
		u.again = u.again || err != nil
		return
	}
	if u.again {
		u.again = false
		clear(u.asked)
	}
}

// need is what is known of a model's size; zero is nothing.
type need struct{ size, missing uint64 }

// misfit is why a download does not fit this worker; an empty why means it does.
type misfit struct {
	state    entity.AssignmentState
	why      string
	freeDisk bool // because of the free disk, not a limit
}

// refusal is a download that was refused, and for which assignment.
type refusal struct {
	need
	misfit
	since int64
}

func (u *WorkerUsecaseImpl) misfit(m need, used, reserve uint64) misfit {
	if why := entity.MemoryProblem(m.size, u.Limits.MaxMemoryBytes); why != "" {
		return misfit{entity.AssignmentTooBigMemory, why, false}
	}
	space := entity.Space{Size: m.size, Missing: m.missing, Used: used, Limit: u.Limits.MaxDiskBytes, FreeUnknown: true}
	if why := space.Problem(reserve); why != "" {
		return misfit{entity.AssignmentTooBigDisk, why, false}
	}
	free, known := u.Host.FreeDiskBytes()
	// The free space of another disk is no reason to refuse anything.
	space.Free, space.FreeUnknown = free, !known || u.Host.GuessesDisk()
	return misfit{entity.AssignmentTooBigDisk, space.Problem(reserve), true}
}

// forget drops refusals of models that are no longer assigned, or were assigned
// again since, so that they get a new try.
func (u *WorkerUsecaseImpl) forget(reply entity.CheckinReply) {
	assigned, since := map[string]bool{}, map[string]int64{}
	for _, name := range reply.Keep {
		assigned[name] = true
	}
	for _, m := range reply.Models { // an older hub sends no Keep
		assigned[m.Name], since[m.Name] = true, m.Since
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for model, no := range u.refused {
		if now := since[model]; !assigned[model] || now != 0 && now != no.since {
			delete(u.refused, model)
			delete(u.failed, model)
		}
	}
}

func (u *WorkerUsecaseImpl) Sync(ctx context.Context) error {
	u.readMemory(ctx)
	// Checked every time: someone may expose Ollama while the worker runs.
	why := u.Host.Exposure(ctx, u.OllamaPort)
	u.exposed.Store(why != "")
	if why != "" {
		slog.Error("not serving: Ollama is exposed", "reason", why)
		_ = u.Drain(ctx)
		return errorlist.ErrExposed
	}
	rep, err := u.report(ctx)
	if err != nil {
		_ = u.Drain(ctx) // without Ollama there is nothing to serve
		return err
	}
	reply, err := u.Hub.Checkin(ctx, rep)
	if err != nil {
		return err
	}
	u.prune(ctx, rep.Installed, reply.Keep)
	u.forget(reply)
	have := entity.Worker{Report: rep}
	for _, m := range reply.Models {
		size, ok := have.InstalledSize(m.Name)
		switch {
		case !ok:
			u.startPull(ctx, m, have.UsedDisk())
		case m.KeepLoaded && entity.FitsMemory(size, u.Limits.MaxMemoryBytes):
			u.warm(ctx, m)
		}
	}
	return nil
}

// prune deletes models that have been unassigned for KeepUnused, so that a
// mistake in the hub's config can be undone before anything is lost.
func (u *WorkerUsecaseImpl) prune(ctx context.Context, installed []entity.InstalledModel, keep []string) {
	if !u.OwnsOllama || u.KeepUnused < 0 || keep == nil {
		return
	}
	wanted := map[string]bool{}
	for _, name := range keep {
		wanted[entity.CanonicalName(name)] = true
	}
	for _, m := range installed {
		name := entity.CanonicalName(m.Name)
		since, seen := u.unused[name]
		switch {
		case wanted[name]:
			delete(u.unused, name)
			continue
		case !seen:
			since = time.Now()
			u.unused[name] = since
			if u.KeepUnused > 0 {
				slog.Info("model is no longer assigned", "model", m.Name, "delete_in", u.KeepUnused)
			}
		}
		if time.Since(since) < u.KeepUnused {
			continue
		}
		if err := u.Ollama.Delete(ctx, m.Name); err != nil {
			slog.Warn("could not delete unused model", "model", m.Name, "error", err)
			continue
		}
		delete(u.unused, name)
		slog.Info("deleted unused model", "model", m.Name, "freed_bytes", m.Size)
	}
}

func (u *WorkerUsecaseImpl) Drain(ctx context.Context) error {
	_, err := u.Hub.Checkin(ctx, entity.Report{Name: u.Name, Address: u.Address, Draining: true})
	return err
}

// startPull downloads one model, stopping as soon as its size shows that it does
// not fit the limits or the free disk. Ollama tells the size of a part when it
// gets to that part: the weights come first, and most models have little else.
func (u *WorkerUsecaseImpl) startPull(ctx context.Context, a entity.Assignment, used uint64) {
	model := a.Name
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, no := u.refused[model]; no || u.busy || u.Now().Sub(u.failed[model]) < pullRetry {
		return
	}
	if no := u.misfit(need{}, used, entity.DiskReserve); no.why != "" { // no room for any model
		slog.Warn("download refused", "model", model, "reason", no.why)
		u.refused[model] = refusal{need{}, no, a.Since}
		return
	}
	u.busy, u.pulling = true, map[string]string{model: "starting"}
	u.pulls.Go(func() {
		slog.Info("downloading", "model", model)
		progress := u.Console.Track("model " + model)
		pullCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		var no misfit
		reserve := entity.DiskReserve
		parts := map[string]need{}   // by status, which names the part
		first := map[string]uint64{} // what Ollama said at first to have of a part
		err := u.Ollama.Pull(pullCtx, model, func(status string, done, total uint64) {
			progress.Update(status, done, total)
			if no.why != "" {
				return
			}
			u.mu.Lock()
			defer u.mu.Unlock()
			// has notes that this much of the part is on the disk. It never goes
			// down: Ollama takes back the progress of a piece it tries again, but
			// writes it to the same place, so the space stays taken.
			has := func(n uint64) (all need) {
				p := parts[status]
				if p.size != total {
					p = need{total, total}
				}
				p.missing = min(p.missing, total-min(n, total))
				parts[status] = p
				for _, p := range parts {
					all.size, all.missing = all.size+p.size, all.missing+p.missing
				}
				return all
			}
			part := strings.TrimPrefix(status, "pulling ")
			if _, seen := first[status]; !seen && total > 0 {
				first[status] = done
				if u.Host.GuessesDisk() {
					u.Host.PartialBytes(part) // finds the folder, if it is the usual one
					if len(first) == 1 && u.Host.GuessesDisk() {
						slog.Warn("free disk not checked: cannot tell where Ollama keeps its models; set OLLAMA_MODELS for the worker too", "model", model)
					}
				}
			}
			all := has(done)
			no = u.misfit(all, used, reserve)
			if no.freeDisk && no.why != "" && total > 0 {
				// After a crash Ollama knows of less than is on the disk.
				n := u.Host.PartialBytes(part)
				if part == "model" {
					n += first[status]
				}
				all = has(n)
				no = u.misfit(all, used, reserve)
			}
			if no.why != "" {
				u.refused[model] = refusal{all, no, a.Since}
				cancel()
				return
			}
			// Once data arrives, other programs may take half of the reserve before
			// the download is given up; else a log file could end one at 99%.
			if all.missing > 0 {
				reserve = entity.DiskReserve / 2
			}
			if total > 0 {
				status = fmt.Sprintf("%s %d%%", status, done*100/total)
			}
			u.pulling[model] = status
		})
		progress.Stop()
		u.mu.Lock()
		defer u.mu.Unlock()
		u.busy = false
		if no.why != "" {
			slog.Warn("download refused", "model", model, "reason", no.why)
			u.failed[model] = u.Now() // free space that goes up and down must not start one each check-in
			delete(u.pulling, model)
			return
		}
		if err != nil {
			if ctx.Err() != nil {
				slog.Info("download stopped", "model", model)
			} else {
				slog.Error("download failed", "model", model, "error", err, "retry_in", pullRetry)
			}
			u.failed[model], u.pulling[model] = u.Now(), "failed: "+err.Error()
			return
		}
		slog.Info("downloaded", "model", model)
		delete(u.pulling, model)
	})
}

func (u *WorkerUsecaseImpl) Wait() { u.pulls.Wait() }

func (u *WorkerUsecaseImpl) warm(ctx context.Context, a entity.Assignment) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if time.Since(u.warmed[a.Name]) < warmEvery {
		return
	}
	u.warmed[a.Name] = time.Now()
	go func() {
		if err := u.Ollama.KeepLoaded(ctx, a.Name, a.Type); err != nil {
			slog.Warn("could not keep model loaded", "model", a.Name, "error", err)
		}
	}()
}
