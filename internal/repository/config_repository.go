package repository

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/william-dwe/hivellama/internal/entity"
)

// ConfigRepository holds the model list: the hub's own models.yaml, which the
// seed file (hive.yaml, from git) replaces whenever its models change.
type ConfigRepository interface {
	// Models is shared: callers must not change it.
	Models() []entity.Model
	// Update writes what change makes of a copy of the list, and returns the
	// result. Nothing else can change the list in between.
	Update(change func([]entity.Model) ([]entity.Model, error)) ([]entity.Model, error)
	// DiffersFromSeed reports whether models differ from the seed file as it
	// was last applied.
	DiffersFromSeed(models []entity.Model) bool
	// AssignedSince tells one assignment from a later one of the same model to
	// the same worker. It is 0 for those that were there at the start.
	AssignedSince(model, worker string) int64
}

type ConfigRepositoryImpl struct {
	path, seed string

	mu      sync.Mutex
	modTime time.Time
	models  []entity.Model
	since   map[[2]string]int64 // by model and worker

	applied     string // fingerprint of the seed last applied
	seedModTime time.Time
	seedSize    int64
	seedError   string // the last one logged
}

// NewConfigRepository fails if there is no readable list to serve; later bad
// edits of either file keep the last good one.
func NewConfigRepository(path, seed string) (*ConfigRepositoryImpl, error) {
	r := &ConfigRepositoryImpl{path: path, seed: seed}
	b, err := os.ReadFile(r.appliedPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	r.applied = strings.TrimSpace(string(b))
	seedErr := r.applySeed()
	if err := r.reload(); err != nil {
		return nil, errors.Join(seedErr, err)
	}
	r.logSeed(seedErr)
	return r, nil
}

// appliedPath keeps the fingerprint, so that a restart is not taken as a change.
func (r *ConfigRepositoryImpl) appliedPath() string {
	return filepath.Join(filepath.Dir(r.path), "hive.yaml.applied")
}

func (r *ConfigRepositoryImpl) AssignedSince(model, worker string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.since[[2]string{model, worker}]
}

// set replaces the list and notes which assignments are new in it.
func (r *ConfigRepositoryImpl) set(models []entity.Model, modTime time.Time) {
	since := map[[2]string]int64{}
	before := map[[2]string]bool{}
	for _, m := range r.models {
		for _, w := range m.Workers {
			before[[2]string{m.Name, w}] = true
		}
	}
	for _, m := range models {
		for _, w := range m.Workers {
			key := [2]string{m.Name, w}
			if before[key] {
				since[key] = r.since[key]
			} else if r.models != nil {
				since[key] = time.Now().UnixNano()
			}
		}
	}
	r.models, r.modTime, r.since = models, modTime, since
}

func (r *ConfigRepositoryImpl) Models() []entity.Model {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.refresh(); err != nil {
		slog.Warn("models not reloaded, keeping the last good list", "error", err)
	}
	return r.models
}

func (r *ConfigRepositoryImpl) refresh() error {
	r.logSeed(r.applySeed())
	return r.reload()
}

func (r *ConfigRepositoryImpl) logSeed(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg != "" && msg != r.seedError {
		slog.Warn("hive.yaml not applied, keeping the current models", "error", err)
	}
	r.seedError = msg
}

// applySeed replaces the list with the seed file's if that file's models have
// changed since it was last applied, or there is no list yet.
func (r *ConfigRepositoryImpl) applySeed() error {
	st, err := os.Stat(r.seed)
	if err != nil {
		return err
	}
	if st.ModTime().Equal(r.seedModTime) && st.Size() == r.seedSize {
		if r.seedError != "" {
			return errors.New(r.seedError)
		}
		return nil
	}
	b, err := os.ReadFile(r.seed)
	if err != nil {
		return err
	}
	models, err := ParseConfig(b)
	if err != nil {
		// Not worth reading again until it changes.
		r.seedModTime, r.seedSize = st.ModTime(), st.Size()
		return err
	}
	sum := fingerprint(models)
	old, err := os.ReadFile(r.path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	if sum != r.applied || missing {
		current, perr := ParseConfig(old)
		if perr != nil {
			current = r.models
		}
		// The list may already match, such as after committing what was
		// changed in the dashboard: then there is nothing to replace.
		if missing || perr != nil || fingerprint(current) != sum {
			if !missing {
				if err := WriteSecret(r.path+".bak", old); err != nil {
					return err
				}
			}
			if err := WriteSecret(r.path, b); err != nil {
				return err
			}
			r.modTime = time.Time{}
			slog.Info("models replaced from hive.yaml", "added", missingFrom(models, current), "dropped", missingFrom(current, models))
		}
		if err := WriteSecret(r.appliedPath(), []byte(sum+"\n")); err != nil {
			return err
		}
		r.applied = sum
	}
	r.seedModTime, r.seedSize, r.seedError = st.ModTime(), st.Size(), ""
	return nil
}

// missingFrom names the models of a that b lacks.
func missingFrom(a, b []entity.Model) []string {
	have := map[string]bool{}
	for _, m := range b {
		have[entity.CanonicalName(m.Name)] = true
	}
	names := []string{}
	for _, m := range a {
		if !have[entity.CanonicalName(m.Name)] {
			names = append(names, m.Name)
		}
	}
	return names
}

// fingerprint covers what the models mean, not how the file spells them.
func fingerprint(models []entity.Model) string {
	same := make([]entity.Model, len(models))
	for i, m := range models {
		m.Name = entity.CanonicalName(m.Name)
		m.Workers = append([]string{}, m.Workers...)
		slices.Sort(m.Workers)
		same[i] = m
	}
	sort.Slice(same, func(i, j int) bool { return same[i].Name < same[j].Name })
	b, _ := json.Marshal(same) // parsed values: cannot fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (r *ConfigRepositoryImpl) DiffersFromSeed(models []entity.Model) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.applied != "" && fingerprint(models) != r.applied
}

func (r *ConfigRepositoryImpl) reload() error {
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
	r.set(models, st.ModTime())
	return nil
}

func (r *ConfigRepositoryImpl) Update(change func([]entity.Model) ([]entity.Model, error)) ([]entity.Model, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// A broken hand edit of models.yaml is not overwritten.
	if err := r.refresh(); err != nil {
		return nil, err
	}
	next, err := change(slices.Clone(r.models))
	if err != nil || reflect.DeepEqual(next, r.models) {
		return r.models, err
	}
	file := configFile{Models: map[string]modelEntry{}}
	for _, m := range next {
		file.Models[m.Name] = modelEntry{Type: m.Type, Workers: m.Workers, KeepLoaded: m.KeepLoaded, SizeGB: m.SizeGB}
	}
	b, err := yaml.Marshal(file)
	if err != nil {
		return nil, err
	}
	// Never write what could not be read back.
	parsed, err := ParseConfig(b)
	if err != nil {
		return nil, err
	}
	const header = "# Written by the hub. Replaced when the models in hive.yaml change.\n"
	if err := WriteSecret(r.path, append([]byte(header), b...)); err != nil {
		return nil, err
	}
	st, err := os.Stat(r.path)
	if err != nil {
		return nil, err
	}
	r.set(parsed, st.ModTime())
	return parsed, nil
}

type configFile struct {
	Models map[string]modelEntry `yaml:"models"`
}

type modelEntry struct {
	Type       entity.ModelType `yaml:"type"`
	Workers    []string         `yaml:"workers,flow"`
	KeepLoaded bool             `yaml:"keep_loaded,omitempty"`
	SizeGB     float64          `yaml:"size_gb,omitempty"`
}

func ParseConfig(b []byte) ([]entity.Model, error) {
	var file configFile
	// An empty or cut-off file must not pass for an empty model list.
	var top map[string]yaml.Node
	if err := yaml.Unmarshal(b, &top); err != nil {
		return nil, err
	}
	if _, ok := top["models"]; !ok {
		return nil, errors.New(`no "models:" key`)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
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
