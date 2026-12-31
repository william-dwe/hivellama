package usecase

import (
	"log/slog"
	"slices"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

// The two keys that always exist; their permission is fixed.
const (
	DefaultKeyName = "default"
	ViewerKeyName  = "viewer"
)

// What a key may do.
const (
	AccessInference = "inference" // use the models
	AccessViewer    = "viewer"    // read the overview
)

type KeyInfo struct {
	Name, Key, Access string
	Enabled, BuiltIn  bool
}

// allKeys is every key with its permission, the built-in ones included.
func allKeys(k repository.Keys) []KeyInfo {
	on := func(name string) bool { return !slices.Contains(k.Off, name) }
	out := []KeyInfo{
		{Name: DefaultKeyName, Key: k.Client, Access: AccessInference, Enabled: on(DefaultKeyName), BuiltIn: true},
		{Name: ViewerKeyName, Key: k.Viewer, Access: AccessViewer, Enabled: on(ViewerKeyName), BuiltIn: true},
	}
	for _, c := range k.Clients {
		access := c.Access
		if access == "" {
			access = AccessInference
		}
		out = append(out, KeyInfo{Name: c.Name, Key: c.Key, Access: access, Enabled: on(c.Name)})
	}
	return out
}

// match returns the name of the enabled key with that access which is secret.
func match(k repository.Keys, secret, access string) (string, bool) {
	for _, i := range allKeys(k) {
		if i.Enabled && i.Access == access && SameKey(secret, i.Key) {
			return i.Name, true
		}
	}
	return "", false
}

func validAccess(a string) bool { return a == AccessInference || a == AccessViewer }

func (u *DashboardUsecaseImpl) ListKeys() ([]KeyInfo, error) {
	k, err := u.Keys.Load()
	if err != nil {
		return nil, err
	}
	return allKeys(k), nil
}

func (u *DashboardUsecaseImpl) AddKey(name, access, source string) (string, error) {
	switch {
	case !entity.ValidWorkerName(name) || name == DefaultKeyName || name == ViewerKeyName:
		return "", errorlist.ErrInvalidKeyName
	case !validAccess(access):
		return "", errorlist.ErrInvalidAccess
	}
	key := repository.NewKey()
	err := u.Keys.Update(func(k *repository.Keys) error {
		if slices.ContainsFunc(k.Clients, func(c repository.ClientKey) bool { return c.Name == name }) {
			return errorlist.ErrKeyExists
		}
		k.Off = slices.DeleteFunc(k.Off, func(n string) bool { return n == name })
		k.Clients = append(k.Clients, repository.ClientKey{Name: name, Key: key, Access: access})
		return nil
	})
	if err == nil {
		slog.Info("key added", "name", name, "access", access, "from", source)
	}
	return key, err
}

func added(k *repository.Keys, name string) int {
	return slices.IndexFunc(k.Clients, func(c repository.ClientKey) bool { return c.Name == name })
}

// ChangeKey turns a key on or off, or changes an added key's permission.
func (u *DashboardUsecaseImpl) ChangeKey(name string, enabled *bool, access, source string) error {
	err := u.Keys.Update(func(k *repository.Keys) error {
		i := added(k, name)
		if i < 0 && name != DefaultKeyName && name != ViewerKeyName {
			return errorlist.ErrUnknownKey
		}
		if access != "" {
			if i < 0 || !validAccess(access) {
				return errorlist.ErrInvalidAccess
			}
			k.Clients[i].Access = access
		}
		if enabled != nil {
			k.Off = slices.DeleteFunc(k.Off, func(n string) bool { return n == name })
			if !*enabled {
				k.Off = append(k.Off, name)
			}
		}
		return nil
	})
	if err == nil {
		slog.Info("key changed", "name", name, "from", source)
	}
	return err
}

// RotateKey replaces a key's secret.
func (u *DashboardUsecaseImpl) RotateKey(name, source string) (string, error) {
	key := repository.NewKey()
	err := u.Keys.Update(func(k *repository.Keys) error {
		switch name {
		case DefaultKeyName:
			k.Client = key
		case ViewerKeyName:
			k.Viewer = key
		default:
			i := added(k, name)
			if i < 0 {
				return errorlist.ErrUnknownKey
			}
			k.Clients[i].Key = key
		}
		return nil
	})
	if err == nil {
		slog.Info("key replaced", "name", name, "from", source)
	}
	return key, err
}

func (u *DashboardUsecaseImpl) RemoveKey(name, source string) error {
	err := u.Keys.Update(func(k *repository.Keys) error {
		i := added(k, name)
		if i < 0 {
			return errorlist.ErrUnknownKey // the built-in ones can only be replaced or turned off
		}
		k.Clients = slices.Delete(k.Clients, i, i+1)
		k.Off = slices.DeleteFunc(k.Off, func(n string) bool { return n == name })
		return nil
	})
	if err == nil {
		slog.Info("key removed", "name", name, "from", source)
	}
	return err
}
