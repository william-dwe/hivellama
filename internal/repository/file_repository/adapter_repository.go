package file_repository

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sync"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
)

// AdapterRepository keeps combos and the vision adapter in the hub's own file.
type AdapterRepository interface {
	Load() (entity.Adapters, error)
	Save(entity.Adapters) error
}

type AdapterRepositoryImpl struct {
	path string
	mu   sync.RWMutex
}

func NewAdapterRepository(path string) *AdapterRepositoryImpl {
	return &AdapterRepositoryImpl{path: path}
}

func (r *AdapterRepositoryImpl) Load() (entity.Adapters, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a := entity.Adapters{}
	b, err := os.ReadFile(r.path)
	if err == nil {
		err = json.Unmarshal(b, &a)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if a.Combos == nil {
		a.Combos = []entity.Combo{}
	}
	if a.Vision.Models == nil {
		a.Vision.Models = []string{}
	}
	return a, err
}

func (r *AdapterRepositoryImpl) Save(a entity.Adapters) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return repository.WriteSecret(r.path, b)
}
