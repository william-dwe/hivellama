package usecase

import (
	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

type AdminUsecase interface {
	// Init creates the client, admin and viewer keys if they are missing.
	Init() error
	ClientKey() (string, error)
	AdminKey() (string, error)
	ViewerKey() (string, error)
	// RotateWorker replaces the worker's key; the old one stops working.
	RotateWorker(name string) (string, error)
	AddWorker(name string) (string, error)
	RemoveWorker(name string) error
}

type AdminUsecaseImpl struct{ keys repository.KeyRepository }

func NewAdminUsecase(k repository.KeyRepository) *AdminUsecaseImpl { return &AdminUsecaseImpl{keys: k} }

func (u *AdminUsecaseImpl) Init() error {
	return u.keys.Update(func(k *repository.Keys) error {
		if k.Client == "" {
			k.Client = repository.NewKey()
		}
		if k.Admin == "" {
			k.Admin = repository.NewKey()
		}
		if k.Viewer == "" {
			k.Viewer = repository.NewKey()
		}
		return nil
	})
}

func (u *AdminUsecaseImpl) ClientKey() (string, error) {
	k, err := u.keys.Load()
	return k.Client, err
}

func (u *AdminUsecaseImpl) AdminKey() (string, error) {
	k, err := u.keys.Load()
	return k.Admin, err
}

func (u *AdminUsecaseImpl) ViewerKey() (string, error) {
	k, err := u.keys.Load()
	return k.Viewer, err
}

func (u *AdminUsecaseImpl) RotateWorker(name string) (string, error) {
	key := repository.NewKey()
	return key, u.keys.Update(func(k *repository.Keys) error {
		if k.Workers[name] == "" {
			return errorlist.ErrUnknownWorker
		}
		k.Workers[name] = key
		return nil
	})
}

func (u *AdminUsecaseImpl) AddWorker(name string) (string, error) {
	if !entity.ValidWorkerName(name) {
		return "", errorlist.ErrInvalidName
	}
	key := repository.NewKey()
	return key, u.keys.Update(func(k *repository.Keys) error {
		if k.Workers[name] != "" {
			return errorlist.ErrWorkerExists
		}
		k.Workers[name] = key
		return nil
	})
}

func (u *AdminUsecaseImpl) RemoveWorker(name string) error {
	return u.keys.Update(func(k *repository.Keys) error {
		if k.Workers[name] == "" {
			return errorlist.ErrUnknownWorker
		}
		delete(k.Workers, name)
		return nil
	})
}
