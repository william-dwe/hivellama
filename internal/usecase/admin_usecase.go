package usecase

import (
	"fmt"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

type AdminUsecase interface {
	// Init creates the client and admin keys if they are missing.
	Init() error
	ClientKey() (string, error)
	AdminKey() (string, error)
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

func (u *AdminUsecaseImpl) AddWorker(name string) (string, error) {
	if !entity.ValidWorkerName(name) {
		return "", fmt.Errorf("worker name must be lowercase letters, digits and dashes")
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
