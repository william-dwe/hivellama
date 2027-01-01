package usecase

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

const (
	minPassword      = 8
	passwordRounds   = 600_000
	passwordKeyBytes = 32
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt) // never fails
	sum, err := pbkdf2.Key(sha256.New, password, salt, passwordRounds, passwordKeyBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2$%d$%x$%x", passwordRounds, salt, sum), nil
}

func checkPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2" {
		return false
	}
	rounds, err1 := strconv.Atoi(parts[1])
	salt, err2 := hex.DecodeString(parts[2])
	want, err3 := hex.DecodeString(parts[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, rounds, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// Login takes the password, or the admin key, which also works when the
// password is forgotten or not yet set.
func (u *DashboardUsecaseImpl) Login(secret, source string) (string, time.Duration, error) {
	keys, err := u.Keys.Load()
	if err != nil {
		return "", 0, err
	}
	if err := u.attempt(source, SameKey(secret, keys.Admin)); err != nil {
		return "", 0, err
	}
	u.hashing.Lock() // one at a time: hashing is deliberately slow
	ok := SameKey(secret, keys.Admin) || checkPassword(secret, keys.Password)
	u.hashing.Unlock()
	if !ok {
		return "", 0, errorlist.ErrUnauthorized
	}
	token := repository.NewKey()
	// Sessions live in memory, so a restart of the hub also ends them.
	lifetime := time.Duration(u.Settings().SessionHours) * time.Hour
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.failed, limitKey(source)) // never the shared entry
	for t, until := range u.sessions {
		if !u.Now().Before(until) {
			delete(u.sessions, t)
		}
	}
	u.sessions[token] = u.Now().Add(lifetime)
	slog.Info("signed in to the dashboard", "from", source)
	return token, lifetime, nil
}

// attempt counts a sign-in before it is checked, so that guesses sent at once
// cannot slip past the limit. The shared limit does not stop the admin key.
func (u *DashboardUsecaseImpl) attempt(source string, adminKey bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	slot, f := window(u.failed, source, u.Now())
	if f.count >= maxFailures {
		if slot == sharedSource && adminKey {
			return nil
		}
		return errorlist.ErrTooManyAttempts
	}
	f.count++
	u.failed[slot] = f
	return nil
}

func (u *DashboardUsecaseImpl) SignedIn(token string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	until, ok := u.sessions[token]
	return ok && u.Now().Before(until)
}

func (u *DashboardUsecaseImpl) Logout(token string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.sessions, token)
}

func (u *DashboardUsecaseImpl) PasswordSet() (bool, error) {
	keys, err := u.Keys.Load()
	return keys.Password != "", err
}

// SetPassword ends every session but the caller's.
func (u *DashboardUsecaseImpl) SetPassword(password, keep, source string) error {
	if len(password) < minPassword || len(password) > 200 {
		return errorlist.ErrWeakPassword
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	if err := u.Keys.Update(func(k *repository.Keys) error { k.Password = hash; return nil }); err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for t := range u.sessions {
		if t != keep {
			delete(u.sessions, t)
		}
	}
	slog.Info("dashboard password set", "from", source)
	return nil
}
