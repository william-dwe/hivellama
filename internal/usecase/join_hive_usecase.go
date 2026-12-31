package usecase

import (
	"crypto/rand"
	"log/slog"
	"sync"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

// Anyone who reaches the hub may ask to join, so asking is bounded.
const (
	maxJoins       = 20 // waiting at once
	maxJoinsAsked  = 5  // from one address, per failureWindow
	joinCodeLength = 8
)

// JoinHiveUsecase lets a device with no key ask to become a worker, and the
// admin decide.
type JoinHiveUsecase interface {
	// Request returns the code to approve and the token that collects the key.
	Request(name, source string) (entity.PendingWorker, string, error)
	// Collect returns no key while the request waits.
	Collect(token, source string) (name, key string, err error)
	Get(code string) (entity.PendingWorker, error)
	Approve(code, source string) error
	Reject(code, source string) error
}

// WorkerKeys makes the key of an approved device.
type WorkerKeys interface {
	AddWorker(name, source string) (string, error)
	RotateWorker(name, source string) (string, error)
}

type JoinHiveUsecaseImpl struct {
	keys    repository.KeyRepository
	workers WorkerKeys
	now     func() time.Time

	mu      sync.Mutex
	waiting map[string]*entity.PendingWorker // by the token each device holds
	asked   map[string]failures              // requests, by address
}

func NewJoinHiveUsecase(k repository.KeyRepository, w WorkerKeys, now func() time.Time) *JoinHiveUsecaseImpl {
	if now == nil {
		now = time.Now
	}
	return &JoinHiveUsecaseImpl{keys: k, workers: w, now: now,
		waiting: map[string]*entity.PendingWorker{}, asked: map[string]failures{}}
}

// Request returns the code to approve and the token that collects the key.
func (u *JoinHiveUsecaseImpl) Request(name, source string) (entity.PendingWorker, string, error) {
	if !entity.ValidWorkerName(name) {
		return entity.PendingWorker{}, "", errorlist.ErrInvalidName
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	f := u.asked[source]
	if u.now().Sub(f.since) >= failureWindow {
		f = failures{since: u.now()}
	}
	if f.count >= maxJoinsAsked {
		return entity.PendingWorker{}, "", errorlist.ErrTooManyAttempts
	}
	f.count++
	u.asked[source] = f
	// A device asking again replaces what it asked before.
	for token, p := range u.waiting {
		if !u.now().Before(p.Expires) || p.Address == source && p.Name == name {
			delete(u.waiting, token)
		}
	}
	if len(u.waiting) >= maxJoins {
		return entity.PendingWorker{}, "", errorlist.ErrTooManyAttempts
	}
	text := rand.Text()
	j := entity.PendingWorker{Code: text[:joinCodeLength/2] + "-" + text[joinCodeLength/2:joinCodeLength],
		Name: name, Address: source, Expires: u.now().Add(entity.JoinLifetime).UTC()}
	token := repository.NewKey()
	u.waiting[token] = &j
	slog.Info("worker asks to join", "worker", name, "code", j.Code, "from", source)
	return j, token, nil
}

// find is called with u.mu held.
func (u *JoinHiveUsecaseImpl) find(code string) (string, *entity.PendingWorker, error) {
	for token, p := range u.waiting {
		if p.Code == code && u.now().Before(p.Expires) {
			return token, p, nil
		}
	}
	return "", nil, errorlist.ErrUnknownJoin
}

func (u *JoinHiveUsecaseImpl) exists(name string) (bool, error) {
	keys, err := u.keys.Load()
	if err != nil {
		return false, err
	}
	_, ok := keys.Workers[name]
	return ok, nil
}

func (u *JoinHiveUsecaseImpl) Get(code string) (entity.PendingWorker, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, p, err := u.find(code)
	if err != nil {
		return entity.PendingWorker{}, err
	}
	j := *p
	j.Replaces, err = u.exists(j.Name)
	return j, err
}

func (u *JoinHiveUsecaseImpl) Approve(code, source string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, p, err := u.find(code)
	if err != nil {
		return err
	}
	p.Approved = true
	slog.Info("worker approved", "worker", p.Name, "code", code, "from", source)
	return nil
}

func (u *JoinHiveUsecaseImpl) Reject(code, source string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	token, p, err := u.find(code)
	if err != nil {
		return err
	}
	delete(u.waiting, token)
	slog.Info("worker rejected", "worker", p.Name, "code", code, "from", source)
	return nil
}

// Collect returns "" while the request waits. Once approved, the key is
// made and handed over one time.
func (u *JoinHiveUsecaseImpl) Collect(token, source string) (name, key string, err error) {
	u.mu.Lock()
	p, ok := u.waiting[token]
	if !ok || !u.now().Before(p.Expires) {
		u.mu.Unlock()
		return "", "", errorlist.ErrUnknownJoin
	}
	name, approved := p.Name, p.Approved
	if approved {
		delete(u.waiting, token)
	}
	u.mu.Unlock()
	if !approved {
		return name, "", nil
	}
	replaces, err := u.exists(name)
	if err != nil {
		return "", "", err
	}
	if replaces {
		key, err = u.workers.RotateWorker(name, source)
	} else {
		key, err = u.workers.AddWorker(name, source)
	}
	return name, key, err
}
