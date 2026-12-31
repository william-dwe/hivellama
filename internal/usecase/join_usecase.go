package usecase

import (
	"crypto/rand"
	"log/slog"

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

// RequestJoin returns the code to approve and the token that collects the key.
func (u *ManageUsecaseImpl) RequestJoin(name, source string) (entity.Join, string, error) {
	if !entity.ValidWorkerName(name) {
		return entity.Join{}, "", errorlist.ErrInvalidName
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	f := u.asked[source]
	if u.Now().Sub(f.since) >= failureWindow {
		f = failures{since: u.Now()}
	}
	if f.count >= maxJoinsAsked {
		return entity.Join{}, "", errorlist.ErrTooManyAttempts
	}
	f.count++
	u.asked[source] = f
	// A device asking again replaces what it asked before.
	for token, p := range u.joins {
		if !u.Now().Before(p.Expires) || p.Address == source && p.Name == name {
			delete(u.joins, token)
		}
	}
	if len(u.joins) >= maxJoins {
		return entity.Join{}, "", errorlist.ErrTooManyAttempts
	}
	text := rand.Text()
	j := entity.Join{Code: text[:joinCodeLength/2] + "-" + text[joinCodeLength/2:joinCodeLength],
		Name: name, Address: source, Expires: u.Now().Add(entity.JoinLifetime).UTC()}
	token := repository.NewKey()
	u.joins[token] = &j
	slog.Info("worker asks to join", "worker", name, "code", j.Code, "from", source)
	return j, token, nil
}

// find is called with u.mu held.
func (u *ManageUsecaseImpl) find(code string) (string, *entity.Join, error) {
	for token, p := range u.joins {
		if p.Code == code && u.Now().Before(p.Expires) {
			return token, p, nil
		}
	}
	return "", nil, errorlist.ErrUnknownJoin
}

func (u *ManageUsecaseImpl) exists(name string) (bool, error) {
	keys, err := u.Keys.Load()
	if err != nil {
		return false, err
	}
	_, ok := keys.Workers[name]
	return ok, nil
}

func (u *ManageUsecaseImpl) Join(code string) (entity.Join, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, p, err := u.find(code)
	if err != nil {
		return entity.Join{}, err
	}
	j := *p
	j.Replaces, err = u.exists(j.Name)
	return j, err
}

func (u *ManageUsecaseImpl) ApproveJoin(code, source string) error {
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

func (u *ManageUsecaseImpl) RejectJoin(code, source string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	token, p, err := u.find(code)
	if err != nil {
		return err
	}
	delete(u.joins, token)
	slog.Info("worker rejected", "worker", p.Name, "code", code, "from", source)
	return nil
}

// CollectJoin returns "" while the request waits. Once approved, the key is
// made and handed over one time.
func (u *ManageUsecaseImpl) CollectJoin(token, source string) (name, key string, err error) {
	u.mu.Lock()
	p, ok := u.joins[token]
	if !ok || !u.Now().Before(p.Expires) {
		u.mu.Unlock()
		return "", "", errorlist.ErrUnknownJoin
	}
	name, approved := p.Name, p.Approved
	if approved {
		delete(u.joins, token)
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
		key, err = u.RotateWorker(name, source)
	} else {
		key, err = u.AddWorker(name, source)
	}
	return name, key, err
}
