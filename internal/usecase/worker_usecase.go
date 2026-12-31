package usecase

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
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
}

const (
	warmEvery = time.Minute // client requests reset Ollama's keep-alive
	pullRetry = 5 * time.Minute
)

type WorkerUsecaseImpl struct {
	WorkerConfig
	exposed atomic.Bool

	mu      sync.Mutex
	pulling map[string]string
	failed  map[string]time.Time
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
	return &WorkerUsecaseImpl{WorkerConfig: c, pulling: map[string]string{}, failed: map[string]time.Time{}, warmed: map[string]time.Time{}, unused: map[string]time.Time{}}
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

func (u *WorkerUsecaseImpl) report(ctx context.Context) (entity.Report, error) {
	r := entity.Report{Name: u.Name, Address: u.Address, RAMBytes: u.Host.RAMBytes(), FreeDiskBytes: u.Host.FreeDiskBytes(), Limits: u.Limits}
	var err error
	if r.OllamaVersion, err = u.Ollama.Version(ctx); err != nil {
		return r, err
	}
	if r.Installed, err = u.Ollama.Installed(ctx); err != nil {
		return r, err
	}
	if r.Loaded, err = u.Ollama.Loaded(ctx); err != nil {
		return r, err
	}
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
	return r, nil
}

func (u *WorkerUsecaseImpl) Sync(ctx context.Context) error {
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
	have := entity.Worker{Report: rep}
	for _, m := range reply.Models {
		size, ok := have.InstalledSize(m.Name)
		switch {
		case !ok:
			u.startPull(ctx, m.Name, have.UsedDisk())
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

// startPull downloads one model, stopping as soon as its size shows it would
// pass the disk or memory limit.
func (u *WorkerUsecaseImpl) startPull(ctx context.Context, model string, used uint64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	disk := u.Limits.MaxDiskBytes
	if u.busy || time.Since(u.failed[model]) < pullRetry || disk > 0 && used >= disk {
		return
	}
	u.busy, u.pulling = true, map[string]string{model: "starting"}
	u.pulls.Go(func() {
		slog.Info("downloading", "model", model)
		progress := u.Console.Track("model " + model)
		pullCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		var over atomic.Bool
		err := u.Ollama.Pull(pullCtx, model, func(status string, done, total uint64) {
			progress.Update(status, done, total)
			if disk > 0 && used+total > disk || !entity.FitsMemory(total, u.Limits.MaxMemoryBytes) {
				over.Store(true)
				cancel()
			}
			if total > 0 {
				status = fmt.Sprintf("%s %d%%", status, done*100/total)
			}
			u.mu.Lock()
			defer u.mu.Unlock()
			u.pulling[model] = status
		})
		progress.Stop()
		if over.Load() {
			err = errorlist.ErrOverLimit
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		u.busy = false
		if err != nil {
			if ctx.Err() != nil {
				slog.Info("download stopped", "model", model)
			} else {
				slog.Error("download failed", "model", model, "error", err, "retry_in", pullRetry)
			}
			u.failed[model], u.pulling[model] = time.Now(), "failed: "+err.Error()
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
