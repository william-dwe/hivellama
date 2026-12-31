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

type SettingsRepository interface {
	// Load returns the defaults for whatever the file does not say.
	Load() (entity.Settings, error)
	Save(entity.Settings) error
}

type SettingsRepositoryImpl struct {
	path string
	mu   sync.RWMutex
}

func NewSettingsRepository(path string) *SettingsRepositoryImpl {
	return &SettingsRepositoryImpl{path: path}
}

func (r *SettingsRepositoryImpl) Load() (entity.Settings, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s := entity.DefaultSettings()
	b, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil || !s.Valid() {
		return entity.DefaultSettings(), errors.Join(err, errors.New("settings.json is not usable"))
	}
	return s, nil
}

func (r *SettingsRepositoryImpl) Save(s entity.Settings) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return repository.WriteSecret(r.path, b)
}
