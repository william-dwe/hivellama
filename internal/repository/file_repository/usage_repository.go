package file_repository

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository"
)

// UsageRepository stores the counters. They hold no prompts or replies.
type UsageRepository interface {
	Load() (entity.Usage, error)
	Save(entity.Usage) error
}

type UsageRepositoryImpl struct{ path string }

func NewUsageRepository(path string) *UsageRepositoryImpl { return &UsageRepositoryImpl{path: path} }

func (r *UsageRepositoryImpl) Load() (entity.Usage, error) {
	var u entity.Usage
	b, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return u, err
	}
	return u, json.Unmarshal(b, &u)
}

func (r *UsageRepositoryImpl) Save(u entity.Usage) error {
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return repository.WriteSecret(r.path, b)
}
