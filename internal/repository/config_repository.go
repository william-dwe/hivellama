package repository

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/william-dwe/hivellama/internal/entity"
)

type ConfigRepository interface {
	Models() []entity.Model
}

type ConfigRepositoryImpl struct {
	path    string
	mu      sync.Mutex
	modTime time.Time
	models  []entity.Model
}

// NewConfigRepository fails on a bad file; later bad edits keep the last good one.
func NewConfigRepository(path string) (*ConfigRepositoryImpl, error) {
	r := &ConfigRepositoryImpl{path: path}
	return r, r.reload()
}

func (r *ConfigRepositoryImpl) Models() []entity.Model {
	if err := r.reload(); err != nil {
		slog.Warn("config not reloaded, keeping the last good one", "error", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.models
}

func (r *ConfigRepositoryImpl) reload() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, err := os.Stat(r.path)
	if err != nil {
		return err
	}
	if st.ModTime().Equal(r.modTime) {
		return nil
	}
	b, err := os.ReadFile(r.path)
	if err != nil {
		return err
	}
	models, err := ParseConfig(b)
	if err != nil {
		return err
	}
	r.models, r.modTime = models, st.ModTime()
	return nil
}

func ParseConfig(b []byte) ([]entity.Model, error) {
	var file struct {
		Models map[string]struct {
			Type       entity.ModelType `yaml:"type"`
			Workers    []string         `yaml:"workers"`
			KeepLoaded bool             `yaml:"keep_loaded"`
			SizeGB     float64          `yaml:"size_gb"`
		} `yaml:"models"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	out := make([]entity.Model, 0, len(file.Models))
	seen := map[string]bool{}
	for name, m := range file.Models {
		if !m.Type.Valid() {
			return nil, fmt.Errorf("model %q: type must be chat, embedding or systemone", name)
		}
		c := entity.CanonicalName(name)
		if seen[c] {
			return nil, fmt.Errorf("model %q is listed twice", name)
		}
		seen[c] = true
		for _, w := range m.Workers {
			if !entity.ValidWorkerName(w) {
				return nil, fmt.Errorf("model %q: invalid worker name %q", name, w)
			}
		}
		out = append(out, entity.Model{Name: name, Type: m.Type, Workers: m.Workers, KeepLoaded: m.KeepLoaded, SizeGB: m.SizeGB})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
