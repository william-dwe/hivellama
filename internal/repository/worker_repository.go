package repository

import (
	"sort"
	"sync"

	"github.com/william-dwe/hivellama/internal/entity"
)

// WorkerRepository is in memory: workers re-register within one check-in of a restart.
type WorkerRepository interface {
	Save(entity.Worker)
	Delete(name string)
	List() []entity.Worker
}

type WorkerRepositoryImpl struct {
	mu      sync.RWMutex
	workers map[string]entity.Worker
}

func NewWorkerRepository() *WorkerRepositoryImpl {
	return &WorkerRepositoryImpl{workers: map[string]entity.Worker{}}
}

func (r *WorkerRepositoryImpl) Save(w entity.Worker) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.workers[w.Name] = w
}

func (r *WorkerRepositoryImpl) Delete(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.workers, name)
}

func (r *WorkerRepositoryImpl) List() []entity.Worker {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]entity.Worker, 0, len(r.workers))
	for _, w := range r.workers {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
