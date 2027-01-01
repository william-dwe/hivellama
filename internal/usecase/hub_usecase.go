// Package usecase holds the rules: keys, assignment, routing and syncing.
package usecase

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
)

type HubUsecase interface {
	// AuthClient returns the name of the client key.
	AuthClient(key string) (string, error)
	AuthWorker(name, key string) error
	Checkin(key string, r entity.Report) (entity.CheckinReply, error)
	Models() []entity.Model
	// Route sends the request to a worker, failing over until one answers, and
	// says which model and worker served it.
	Route(ctx context.Context, path, model string, body []byte) (Routed, error)
	// Overview is everything an admin page shows.
	Overview() (entity.Overview, error)
}

type HubConfig struct {
	Keys     repository.KeyRepository
	Config   repository.ConfigRepository
	Workers  repository.WorkerRepository
	Upstream repository.UpstreamRepository
	Adapters file_repository.AdapterRepository // nil: no combos or vision adapter
	Routing  file_repository.RoutingRepository // nil: every model uses the default
	Hold     time.Duration                     // 0: holdLimit
	Now      func() time.Time
}

// Routed is a reply on its way; call Done after reading it.
type Routed struct {
	Model, Worker string
	Response      *http.Response
	// Since is when this reply began to be made, where the hub held it back or
	// tried other workers first; else zero.
	Since time.Time
	Done  func()
}

type knownModel struct {
	size    uint64
	asked   time.Time
	details *entity.ModelDetails
}

type HubUsecaseImpl struct {
	HubConfig
	mu       sync.Mutex
	inFlight map[string]int
	turns    map[string]int // round-robin position per combo
	known    map[string]knownModel

	workerTurns  map[string]int // round-robin position per model
	routingError string         // the last one logged
}

func NewHubUsecase(c HubConfig) *HubUsecaseImpl {
	if c.Now == nil {
		c.Now = time.Now
	}
	u := &HubUsecaseImpl{HubConfig: c, inFlight: map[string]int{}, turns: map[string]int{}, known: map[string]knownModel{}, workerTurns: map[string]int{}}
	u.routing() // logs a damaged file at start
	return u
}

// SameKey compares in constant time; an empty stored key never matches.
func SameKey(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func (u *HubUsecaseImpl) auth(key string, pick func(repository.Keys) string) error {
	keys, err := u.Keys.Load()
	if err != nil || !SameKey(key, pick(keys)) {
		return errorlist.ErrUnauthorized
	}
	return nil
}

func (u *HubUsecaseImpl) AuthClient(key string) (string, error) {
	keys, err := u.Keys.Load()
	if err == nil {
		if name, ok := match(keys, key, AccessInference); ok {
			return name, nil
		}
	}
	return "", errorlist.ErrUnauthorized
}

func (u *HubUsecaseImpl) AuthWorker(name, key string) error {
	return u.auth(key, func(k repository.Keys) string { return k.Workers[name] })
}

func (u *HubUsecaseImpl) Checkin(key string, r entity.Report) (entity.CheckinReply, error) {
	var reply entity.CheckinReply
	if err := u.auth(key, func(k repository.Keys) string { return k.Workers[r.Name] }); err != nil {
		return reply, err
	}
	addr, err := netip.ParseAddrPort(r.Address)
	if err != nil || !entity.IsTailnet(addr.Addr()) {
		return reply, fmt.Errorf("%w: address must be a Tailscale ip:port", errorlist.ErrBadReport)
	}
	// A draining report carries only name and address: keep what was known.
	if r.Draining {
		if old, ok := u.worker(r.Name); ok {
			addr := r.Address
			r = old.Report
			r.Address, r.Draining = addr, true
		}
	}
	w := entity.Worker{Report: r, LastSeen: u.Now()}
	u.Workers.Save(w)
	reply.Models, reply.Keep = []entity.Assignment{}, []string{}
	for _, m := range u.Config.Models() {
		if !slices.Contains(m.Workers, w.Name) {
			continue
		}
		reply.Keep = append(reply.Keep, m.Name)
		if why, _ := u.misfit(m, w); why == fits {
			reply.Models = append(reply.Models, entity.Assignment{Name: m.Name, Type: m.Type, KeepLoaded: m.KeepLoaded, Since: u.Config.AssignedSince(m.Name, w.Name)})
		}
	}
	return reply, nil
}

const fits = entity.AssignmentState("")

// misfit says why a model can't be assigned to a worker, or fits; for the disk
// also in words. The size comes from the installed copy, else from size_gb; with
// neither only the worker checks, once Ollama tells it the size. The free disk is
// left to a worker that checks it: part of the model may be there already. For
// any other, free space may be that of the wrong disk, so there is no reserve.
func (u *HubUsecaseImpl) misfit(m entity.Model, w entity.Worker) (entity.AssignmentState, string) {
	size, installed := w.InstalledSize(m.Name)
	if !installed {
		size = uint64(m.SizeGB * 1e9)
	}
	switch {
	case size == 0:
		return fits, ""
	case !entity.FitsMemory(size, w.RAMBytes) && w.RAMBytes > 0, !entity.FitsMemory(size, w.MaxMemoryBytes):
		return entity.AssignmentTooBigMemory, ""
	case installed:
		return fits, ""
	case w.FreeDiskUnknown && !w.ChecksDisk:
		return entity.AssignmentTooBigDisk, "the worker could not read its free disk space"
	}
	if why := (entity.Space{Size: size, Missing: size, Used: w.UsedDisk(), Limit: w.MaxDiskBytes,
		Free: w.FreeDiskBytes, FreeUnknown: w.ChecksDisk}).Problem(0); why != "" {
		return entity.AssignmentTooBigDisk, why
	}
	return fits, ""
}

func (u *HubUsecaseImpl) worker(name string) (entity.Worker, bool) {
	for _, w := range u.Workers.List() {
		if w.Name == name {
			return w, true
		}
	}
	return entity.Worker{}, false
}

func (u *HubUsecaseImpl) Models() []entity.Model {
	var out []entity.Model
	for _, m := range u.Config.Models() {
		if len(u.candidates(m)) > 0 {
			out = append(out, m)
		}
	}
	for _, c := range u.adapters().Combos {
		if slices.ContainsFunc(c.Models, func(name string) bool {
			m, err := u.find(chatPath, name)
			return err == nil && len(u.candidates(m)) > 0
		}) {
			out = append(out, entity.Model{Name: c.Name, Type: entity.TypeChat})
		}
	}
	return out
}

// candidates are online, assigned workers that have the model: loaded first,
// then least busy.
func (u *HubUsecaseImpl) candidates(m entity.Model) []entity.Worker {
	keys, err := u.Keys.Load()
	if err != nil {
		return nil
	}
	var out []entity.Worker
	for _, w := range u.Workers.List() {
		_, installed := w.InstalledSize(m.Name)
		if installed && keys.Workers[w.Name] != "" && slices.Contains(m.Workers, w.Name) && w.Online(u.Now()) {
			out = append(out, w)
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].HasLoaded(m.Name), out[j].HasLoaded(m.Name)
		if a != b {
			return a
		}
		return u.inFlight[out[i].Name] < u.inFlight[out[j].Name]
	})
	return out
}

func (u *HubUsecaseImpl) find(path, model string) (entity.Model, error) {
	for _, m := range u.Config.Models() {
		if entity.CanonicalName(m.Name) == entity.CanonicalName(model) {
			if entity.Endpoints[path] != m.Type {
				return m, errorlist.ErrWrongType
			}
			return m, nil
		}
	}
	return entity.Model{}, errorlist.ErrUnknownModel
}

func (u *HubUsecaseImpl) add(worker string, n int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.inFlight[worker] += n
}

// retryable statuses mean another worker may do better.
func retryable(status int) bool {
	return status >= 500 || status == 401 || status == 403 || status == 404 || status == 429
}

func (u *HubUsecaseImpl) Route(ctx context.Context, path, model string, body []byte) (Routed, error) {
	names := u.plan(ctx, path, model, body)
	var failed error
	for i, name := range names {
		b := body
		if name != model {
			var err error
			if b, err = withModel(body, name); err != nil {
				return Routed{}, err
			}
		}
		r, err := u.send(ctx, path, name, b)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return Routed{}, ctx.Err()
			}
			failed = err
		case retryable(r.Response.StatusCode) && i < len(names)-1:
			r.Done()
		default:
			return r, nil
		}
	}
	return Routed{}, failed
}

// send tries one model on every worker that has it: as its routing setting says,
// or by default the loaded and least busy first.
func (u *HubUsecaseImpl) send(ctx context.Context, path, model string, body []byte) (Routed, error) {
	m, err := u.find(path, model)
	if err != nil {
		return Routed{}, err
	}
	keys, err := u.Keys.Load()
	if err != nil {
		return Routed{}, err
	}
	candidates := u.candidates(m)
	settings, _ := u.routing()
	if s, ok := settings[entity.CanonicalName(m.Name)]; ok {
		return u.sendInOrder(ctx, path, m.Name, keys, u.arrange(m.Name, s, candidates), body)
	}
	for i, w := range candidates {
		u.add(w.Name, 1)
		res, err := u.Upstream.Send(ctx, "http://"+w.Address, path, keys.Workers[w.Name], body)
		if err == nil && (!retryable(res.StatusCode) || i == len(candidates)-1) {
			return Routed{Model: m.Name, Worker: w.Name, Response: res, Done: func() { res.Body.Close(); u.add(w.Name, -1) }}, nil
		}
		u.add(w.Name, -1)
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
		}
		if ctx.Err() != nil {
			return Routed{}, ctx.Err()
		}
	}
	return Routed{}, errorlist.ErrNoWorker
}
