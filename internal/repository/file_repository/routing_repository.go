package file_repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository"
)

// RoutingRepository keeps the routing settings of models, by canonical name, in
// the hub's own file: hive.yaml replaces the model list, and must not lose them.
type RoutingRepository interface {
	// Load returns ErrRoutingDamaged, and no settings at all, when the file
	// exists but any part of it is not usable.
	Load() (map[string]entity.Routing, error)
	// Update writes what change makes of the settings. It leaves a damaged file
	// as it is, for its owner to repair.
	Update(change func(map[string]entity.Routing) error) error
}

type RoutingRepositoryImpl struct {
	path string
	mu   sync.RWMutex
}

type routingFile struct {
	Models map[string]entity.Routing `json:"models"`
}

func NewRoutingRepository(path string) *RoutingRepositoryImpl {
	return &RoutingRepositoryImpl{path: path}
}

func (r *RoutingRepositoryImpl) Load() (map[string]entity.Routing, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.load()
}

func (r *RoutingRepositoryImpl) load() (map[string]entity.Routing, error) {
	b, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]entity.Routing{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errorlist.ErrRoutingDamaged, err)
	}
	models, err := parseRouting(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errorlist.ErrRoutingDamaged, err)
	}
	return models, nil
}

// parseRouting takes any model name: hive.yaml may list ones that the dashboard
// would refuse, and those can have a setting too.
func parseRouting(b []byte) (map[string]entity.Routing, error) {
	var f routingFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Models == nil {
		return nil, errors.New("it has no models")
	}
	out := map[string]entity.Routing{}
	// Sorted, so that the same damage is always reported the same way.
	for _, name := range slices.Sorted(maps.Keys(f.Models)) {
		s := f.Models[name]
		key := entity.CanonicalName(name)
		if _, twice := out[key]; twice || !s.Valid() {
			return nil, fmt.Errorf("the setting of %q", name)
		}
		out[key] = s
	}
	return out, nil
}

func (r *RoutingRepositoryImpl) Update(change func(map[string]entity.Routing) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	models, err := r.load()
	if err != nil {
		return err
	}
	if err := change(models); err != nil {
		return err
	}
	b, err := json.MarshalIndent(routingFile{models}, "", "  ")
	if err != nil {
		return err
	}
	// Never write what could not be read back.
	if _, err := parseRouting(b); err != nil {
		return err
	}
	return repository.WriteSecret(r.path, b)
}
