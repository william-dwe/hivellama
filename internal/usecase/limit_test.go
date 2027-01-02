package usecase

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

func TestLimitKey(t *testing.T) {
	for source, want := range map[string]string{
		"2001:db8:1:2:3:4:5:6":    "2001:db8:1:2::/64",
		"2001:db8:1:2::9":         "2001:db8:1:2::/64",
		"2001:db8:1:3::9":         "2001:db8:1:3::/64",
		"fd00:db8:1:2::9":         "fd00:db8:1:2::9", // private
		"fe80::9":                 "fe80::9",
		"::1":                     "::1",
		"203.0.113.5":             "203.0.113.5",
		"::ffff:203.0.113.5":      "::ffff:203.0.113.5",
		"@":                       "@",
		"2001:db8:1:2::9%made-up": "2001:db8:1:2::9%made-up",
	} {
		if got := limitKey(source); got != want {
			t.Errorf("%q: got %q, want %q", source, got, want)
		}
	}
}

type limitRig struct {
	t             *testing.T
	u             *DashboardUsecaseImpl
	join          *JoinHiveUsecaseImpl
	admin, viewer string
	clock         time.Time
}

func newLimitRig(t *testing.T) *limitRig {
	t.Helper()
	keys := repository.NewKeyRepository(filepath.Join(t.TempDir(), "keys.json"))
	credentials := NewCredentialUsecase(keys)
	if err := credentials.Init(); err != nil {
		t.Fatal(err)
	}
	r := &limitRig{t: t, clock: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	now := func() time.Time { return r.clock }
	r.admin, _ = credentials.AdminKey()
	r.viewer, _ = credentials.ViewerKey()
	r.u = NewDashboardUsecase(DashboardConfig{Keys: keys, Now: now})
	r.join = NewJoinHiveUsecase(keys, r.u, now)
	return r
}

// fill puts maxSources addresses in m, each at count, as of the rig's clock.
func (r *limitRig) fill(m map[string]failures, count int) {
	for i := range maxSources {
		m[fmt.Sprintf("made-up-%d", i)] = failures{count: count, since: r.clock}
	}
}

func (r *limitRig) want(want error, got error, why string) {
	r.t.Helper()
	if !errors.Is(got, want) {
		r.t.Errorf("%s: got %v, want %v", why, got, want)
	}
}

func newSource(i int) string { return fmt.Sprintf("198.51.100.%d", i) }

func TestExpiredSourcesAreSwept(t *testing.T) {
	r := newLimitRig(t)
	for i := range 50 {
		r.u.AuthRead("wrong", newSource(i))
		r.join.Request("beta", newSource(i))
	}
	r.clock = r.clock.Add(failureWindow)
	r.u.AuthRead("wrong", "203.0.113.5")
	r.join.Request("beta", "203.0.113.5")
	if len(r.u.failed) != 1 || len(r.join.asked) != 1 {
		t.Errorf("left: %d failed, %d asked", len(r.u.failed), len(r.join.asked))
	}
}

// With the map full, new addresses share one limit: it grows no further, the
// blocked stay blocked, and a right key still works.
func TestFullKeyLimit(t *testing.T) {
	r := newLimitRig(t)
	r.fill(r.u.failed, maxFailures)
	for i := range maxFailures {
		r.want(errorlist.ErrUnauthorized, r.u.AuthRead("wrong", newSource(i)), "a new address")
	}
	for i := maxFailures; i < 100; i++ {
		r.want(errorlist.ErrTooManyAttempts, r.u.AuthRead("wrong", newSource(i)), "the shared limit")
	}
	if len(r.u.failed) > maxSources+1 {
		t.Errorf("the map grew to %d", len(r.u.failed))
	}
	r.want(nil, r.u.AuthWrite(r.admin, "203.0.113.5"), "the admin from a new address")
	r.want(nil, r.u.AuthRead(r.viewer, "203.0.113.5"), "the viewer from a new address")
	r.want(errorlist.ErrTooManyAttempts, r.u.AuthWrite(r.admin, "made-up-1"), "a blocked address")
	r.clock = r.clock.Add(failureWindow)
	r.want(errorlist.ErrUnauthorized, r.u.AuthRead("wrong", "203.0.113.6"), "a minute later")
	if len(r.u.failed) != 1 {
		t.Errorf("left: %d", len(r.u.failed))
	}
}

func TestFullSignInLimit(t *testing.T) {
	r := newLimitRig(t)
	chosen := repository.NewKey() // the password: any string but the admin key
	if err := r.u.SetPassword(chosen, "", "203.0.113.1"); err != nil {
		t.Fatal(err)
	}
	r.fill(r.u.failed, maxFailures)
	login := func(secret, source string) error {
		_, _, err := r.u.Login(secret, source)
		return err
	}
	for i := range maxFailures {
		r.want(errorlist.ErrUnauthorized, login("wrong", newSource(i)), "a new address")
	}
	r.want(errorlist.ErrTooManyAttempts, login("wrong", "203.0.113.5"), "the shared limit")
	r.want(errorlist.ErrTooManyAttempts, login(chosen, "203.0.113.5"), "the password past the shared limit")
	r.want(nil, login(r.admin, "203.0.113.5"), "the admin key")
	r.want(errorlist.ErrTooManyAttempts, login("wrong", "203.0.113.5"), "the shared limit after a sign-in")
	r.want(errorlist.ErrTooManyAttempts, login(r.admin, "made-up-1"), "a blocked address")
	if len(r.u.failed) > maxSources+1 {
		t.Errorf("the map grew to %d", len(r.u.failed))
	}
}

func TestFullJoinLimit(t *testing.T) {
	r := newLimitRig(t)
	r.fill(r.join.asked, 1)
	ask := func(source string) error {
		_, _, err := r.join.Request("beta", source)
		return err
	}
	for i := range maxJoinsAsked {
		r.want(nil, ask(newSource(i)), "a new address")
	}
	for i := maxJoinsAsked; i < 50; i++ {
		r.want(errorlist.ErrTooManyAttempts, ask(newSource(i)), "the shared limit")
	}
	r.want(nil, ask("made-up-1"), "an address that has its own limit")
	if len(r.join.asked) > maxSources+1 {
		t.Errorf("the map grew to %d", len(r.join.asked))
	}
}
