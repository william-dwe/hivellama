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
)

type Status struct {
	Workers  []entity.Worker
	Models   []entity.Model
	Warnings []string
	Now      time.Time
}

type HubUsecase interface {
	AuthClient(key string) error
	AuthAdmin(key string) error
	AuthWorker(name, key string) error
	Checkin(key string, r entity.Report) (entity.CheckinReply, error)
	Models() []entity.Model
	// Route sends the request to a worker, failing over until one answers.
	Route(ctx context.Context, path, model string, body []byte) (worker string, res *http.Response, done func(), err error)
	Status() Status
}

type HubConfig struct {
	Keys     repository.KeyRepository
	Config   repository.ConfigRepository
	Workers  repository.WorkerRepository
	Upstream repository.UpstreamRepository
	Now      func() time.Time
}

type HubUsecaseImpl struct {
	HubConfig
	mu       sync.Mutex
	inFlight map[string]int
}

func NewHubUsecase(c HubConfig) *HubUsecaseImpl {
	if c.Now == nil {
		c.Now = time.Now
	}
	return &HubUsecaseImpl{HubConfig: c, inFlight: map[string]int{}}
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

func (u *HubUsecaseImpl) AuthClient(key string) error {
	return u.auth(key, func(k repository.Keys) string { return k.Client })
}

func (u *HubUsecaseImpl) AuthAdmin(key string) error {
	return u.auth(key, func(k repository.Keys) string { return k.Admin })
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
	w := entity.Worker{Report: r, LastSeen: u.Now()}
	u.Workers.Save(w)
	reply.Models, reply.Keep = []entity.Assignment{}, []string{}
	for _, m := range u.Config.Models() {
		if !slices.Contains(m.Workers, w.Name) {
			continue
		}
		reply.Keep = append(reply.Keep, m.Name)
		if u.misfit(m, w) == "" {
			reply.Models = append(reply.Models, entity.Assignment{Name: m.Name, Type: m.Type, KeepLoaded: m.KeepLoaded})
		}
	}
	return reply, nil
}

// misfit says why a model can't be assigned to a worker, or "". The size comes
// from the installed copy, else from size_gb; with neither there is no check.
func (u *HubUsecaseImpl) misfit(m entity.Model, w entity.Worker) string {
	size, installed := w.InstalledSize(m.Name)
	if !installed {
		size = uint64(m.SizeGB * 1e9)
	}
	switch {
	case size == 0:
		return ""
	case !entity.FitsMemory(size, w.RAMBytes) && w.RAMBytes > 0, !entity.FitsMemory(size, w.MaxMemoryBytes):
		return fmt.Sprintf("%s needs more memory than %s shares", m.Name, w.Name)
	case !installed && (size > w.FreeDiskBytes || w.MaxDiskBytes > 0 && w.UsedDisk()+size > w.MaxDiskBytes):
		return fmt.Sprintf("%s needs more disk than %s shares", m.Name, w.Name)
	}
	return ""
}

func (u *HubUsecaseImpl) Models() []entity.Model {
	var out []entity.Model
	for _, m := range u.Config.Models() {
		if len(u.candidates(m)) > 0 {
			out = append(out, m)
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

func (u *HubUsecaseImpl) Route(ctx context.Context, path, model string, body []byte) (string, *http.Response, func(), error) {
	m, err := u.find(path, model)
	if err != nil {
		return "", nil, nil, err
	}
	keys, err := u.Keys.Load()
	if err != nil {
		return "", nil, nil, err
	}
	candidates := u.candidates(m)
	for i, w := range candidates {
		u.add(w.Name, 1)
		res, err := u.Upstream.Send(ctx, "http://"+w.Address, path, keys.Workers[w.Name], body)
		if err == nil && (!retryable(res.StatusCode) || i == len(candidates)-1) {
			return w.Name, res, func() { res.Body.Close(); u.add(w.Name, -1) }, nil
		}
		u.add(w.Name, -1)
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
		}
		if ctx.Err() != nil {
			return "", nil, nil, ctx.Err()
		}
	}
	return "", nil, nil, errorlist.ErrNoWorker
}

func (u *HubUsecaseImpl) Status() Status {
	s := Status{Workers: u.Workers.List(), Models: u.Config.Models(), Now: u.Now()}
	for _, m := range s.Models {
		for _, w := range s.Workers {
			if slices.Contains(m.Workers, w.Name) {
				if why := u.misfit(m, w); why != "" {
					s.Warnings = append(s.Warnings, why)
				}
			}
		}
	}
	return s
}
