package entity

import "slices"

// Routing is how the hub picks among the workers that have one model. Combos
// use the same two strategies to pick among models.
type Routing struct {
	Mode Strategy `json:"mode"`
	// Workers is the order to try; workers it does not name go last, by name.
	Workers []string `json:"workers"`
}

func (r Routing) Valid() bool {
	if r.Mode != StrategyFallback && r.Mode != StrategyRoundRobin {
		return false
	}
	for i, w := range r.Workers {
		if !ValidWorkerName(w) || slices.Contains(r.Workers[:i], w) {
			return false
		}
	}
	return true
}
