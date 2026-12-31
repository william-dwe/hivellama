package usecase

import (
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
)

// ManageUsecase is what the admin API may do. source is the caller's IP.
type ManageUsecase interface {
	// AuthRead accepts the admin or viewer key; AuthWrite the admin key only.
	AuthRead(key, source string) error
	AuthWrite(key, source string) error
	AddWorker(name, source string) (string, error)
	RotateWorker(name, source string) (string, error)
	RemoveWorker(name, source string) error
	// PutModel and DeleteModel need the revision the caller last saw.
	PutModel(rev string, m entity.Model, source string) (string, error)
	DeleteModel(rev, name, source string) (string, error)

	// Login returns the session token and how long it lasts.
	Login(secret, source string) (string, time.Duration, error)
	SignedIn(token string) bool
	Logout(token string)
	PasswordSet() (bool, error)
	SetPassword(password, keep, source string) error

	ListKeys() ([]KeyInfo, error)
	AddKey(name, access, source string) (string, error)
	ChangeKey(name string, enabled *bool, access, source string) error
	RotateKey(name, source string) (string, error)
	RemoveKey(name, source string) error

	Adapters() (entity.Adapters, error)
	SaveAdapters(a entity.Adapters, source string) error

	RequestJoin(name, source string) (entity.Join, string, error)
	CollectJoin(token, source string) (name, key string, err error)
	Join(code string) (entity.Join, error)
	ApproveJoin(code, source string) error
	RejectJoin(code, source string) error

	Settings() entity.Settings
	SaveSettings(s entity.Settings, source string) error
}

type ManageConfig struct {
	Keys    repository.KeyRepository
	Config  repository.ConfigRepository
	Workers repository.WorkerRepository
	// AdapterRepo is the same one the hub routes by.
	AdapterRepo file_repository.AdapterRepository
	// SettingsRepo nil means the defaults, which then cannot be changed.
	SettingsRepo file_repository.SettingsRepository
	Now          func() time.Time
}

// This many wrong keys from one address block it until the window ends.
const (
	maxFailures   = 10
	failureWindow = time.Minute
)

type failures struct {
	count int
	since time.Time
}

type ManageUsecaseImpl struct {
	ManageConfig
	admin AdminUsecase

	models sync.Mutex // one change to the model list at a time

	hashing sync.Mutex

	mu       sync.Mutex
	failed   map[string]failures
	sessions map[string]time.Time // token -> expiry

	joins map[string]*entity.Join // waiting devices, by the token each holds; under mu
	asked map[string]failures     // requests to join, by address
}

func NewManageUsecase(c ManageConfig) *ManageUsecaseImpl {
	if c.Now == nil {
		c.Now = time.Now
	}
	return &ManageUsecaseImpl{joins: map[string]*entity.Join{}, asked: map[string]failures{}, ManageConfig: c, admin: NewAdminUsecase(c.Keys), failed: map[string]failures{}, sessions: map[string]time.Time{}}
}

func (u *ManageUsecaseImpl) AuthRead(key, source string) error  { return u.auth(key, source, false) }
func (u *ManageUsecaseImpl) AuthWrite(key, source string) error { return u.auth(key, source, true) }

func (u *ManageUsecaseImpl) auth(key, source string, write bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	f := u.window(source)
	if f.count >= maxFailures {
		return errorlist.ErrTooManyAttempts
	}
	keys, err := u.Keys.Load()
	if err != nil {
		return err
	}
	_, viewer := match(keys, key, AccessViewer)
	switch {
	case SameKey(key, keys.Admin):
		return nil
	case viewer:
		if write {
			return errorlist.ErrReadOnlyKey
		}
		return nil
	}
	if key != "" { // no key at all is not a guess
		f.count++
		u.failed[source] = f
		if f.count == maxFailures {
			slog.Warn("too many wrong admin keys", "from", source)
		}
	}
	return errorlist.ErrUnauthorized
}

func (u *ManageUsecaseImpl) AddWorker(name, source string) (string, error) {
	key, err := u.admin.AddWorker(name)
	if err != nil {
		return "", err
	}
	u.Workers.Delete(name) // forget a namesake revoked from the command line
	slog.Info("worker added", "worker", name, "from", source)
	return key, nil
}

func (u *ManageUsecaseImpl) RotateWorker(name, source string) (string, error) {
	key, err := u.admin.RotateWorker(name)
	if err != nil {
		return "", err
	}
	slog.Info("worker key replaced", "worker", name, "from", source)
	return key, nil
}

// RemoveWorker revokes the key first, then takes the worker off every model.
func (u *ManageUsecaseImpl) RemoveWorker(name, source string) error {
	u.models.Lock()
	defer u.models.Unlock()
	if err := u.admin.RemoveWorker(name); err != nil {
		return err
	}
	u.Workers.Delete(name)
	slog.Info("worker revoked", "worker", name, "from", source)
	_, err := u.Config.Update(func(models []entity.Model) ([]entity.Model, error) {
		for i, m := range models {
			if slices.Contains(m.Workers, name) {
				models[i].Workers = slices.DeleteFunc(slices.Clone(m.Workers), func(w string) bool { return w == name })
			}
		}
		return models, nil
	})
	return err
}

// edit applies change if rev still names the models, and returns the new
// revision. The caller holds u.models.
func (u *ManageUsecaseImpl) edit(rev string, change func([]entity.Model) ([]entity.Model, error)) (string, error) {
	next, err := u.Config.Update(func(models []entity.Model) ([]entity.Model, error) {
		switch {
		case rev == "":
			return nil, errorlist.ErrRevisionRequired
		case rev != revision(models):
			return nil, errorlist.ErrStaleRevision
		}
		models, err := change(models)
		if err != nil {
			return nil, err
		}
		sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
		return models, nil
	})
	if err != nil {
		return "", err
	}
	return revision(next), nil
}

func named(name string) func(entity.Model) bool {
	return func(m entity.Model) bool { return entity.CanonicalName(m.Name) == entity.CanonicalName(name) }
}

func (u *ManageUsecaseImpl) PutModel(rev string, m entity.Model, source string) (string, error) {
	u.models.Lock()
	defer u.models.Unlock()
	next, err := u.edit(rev, func(models []entity.Model) ([]entity.Model, error) {
		if err := u.check(m); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(models, named(m.Name)); i >= 0 {
			models[i] = m
			return models, nil
		}
		return append(models, m), nil
	})
	if err == nil {
		slog.Info("model saved", "model", m.Name, "type", m.Type, "workers", m.Workers, "from", source)
	}
	return next, err
}

func (u *ManageUsecaseImpl) check(m entity.Model) error {
	invalid := func(why string) error { return fmt.Errorf("%w: %s", errorlist.ErrInvalidModel, why) }
	switch {
	case !entity.ValidModelName(m.Name):
		return invalid("name")
	case !m.Type.Valid():
		return invalid("type must be chat, embedding or systemone")
	case m.SizeGB < 0 || m.SizeGB > 1e6:
		return invalid("size_gb")
	}
	keys, err := u.Keys.Load()
	if err != nil {
		return err
	}
	for i, w := range m.Workers {
		if keys.Workers[w] == "" {
			return fmt.Errorf("%w: %q", errorlist.ErrUnknownWorker, w)
		}
		if slices.Contains(m.Workers[:i], w) {
			return invalid("a worker is listed twice")
		}
	}
	return nil
}

func (u *ManageUsecaseImpl) DeleteModel(rev, name, source string) (string, error) {
	u.models.Lock()
	defer u.models.Unlock()
	next, err := u.edit(rev, func(models []entity.Model) ([]entity.Model, error) {
		i := slices.IndexFunc(models, named(name))
		if i < 0 {
			return nil, errorlist.ErrUnknownModel
		}
		return slices.Delete(models, i, i+1), nil
	})
	if err == nil {
		slog.Info("model removed", "model", name, "from", source)
	}
	return next, err
}

// window is source's count of wrong keys; the caller holds u.mu.
func (u *ManageUsecaseImpl) window(source string) failures {
	now := u.Now()
	f := u.failed[source]
	if now.Sub(f.since) >= failureWindow {
		delete(u.failed, source)
		f = failures{since: now}
	}
	return f
}
