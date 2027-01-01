package entity

import (
	"fmt"
	"math"
)

// DiskReserve is the space a download must leave free on the device. A system
// with a full disk fails in many ways: it can't swap, log or save files.
const DiskReserve uint64 = 5e9

// Space is what a model needs on a device, and what the device has.
type Space struct {
	Size    uint64 // the whole model, as far as it is known; 0 is not at all
	Missing uint64 // the part of Size that is not on the disk yet
	Used    uint64 // all downloaded models together
	Limit   uint64 // of Used; 0 means none
	Free    uint64
	// FreeUnknown skips the check of Free.
	FreeUnknown bool
}

// Problem says in words why the model does not fit while reserve stays free, or "".
func (s Space) Problem(reserve uint64) string {
	switch {
	case s.Limit > 0 && s.Used >= s.Limit:
		return fmt.Sprintf("this worker's %s for models is already in use", atMost(s.Limit))
	case s.Limit > 0 && s.Used+s.Size > s.Limit:
		return fmt.Sprintf("needs %s, but only %s is left of this worker's %s for models",
			atLeast(s.Size), atMost(s.Limit-s.Used), atMost(s.Limit))
	case !s.FreeUnknown && s.Size == 0 && reserve > s.Free:
		return fmt.Sprintf("a download must leave %s free, but only %s is free", atLeast(reserve), atMost(s.Free))
	case !s.FreeUnknown && reserve == 0 && s.Missing > s.Free:
		return fmt.Sprintf("needs %s, but only %s is free", atLeast(s.Missing), atMost(s.Free))
	case !s.FreeUnknown && s.Missing > 0 && s.Missing+reserve > s.Free:
		return fmt.Sprintf("needs %s (%s to download and %s kept free), but only %s is free",
			atLeast(s.Missing+reserve), atLeast(s.Missing), atLeast(reserve), atMost(s.Free))
	}
	return ""
}

// MemoryProblem says in words why a model of this size is over the limit, or "".
func MemoryProblem(size, limit uint64) string {
	if FitsMemory(size, limit) {
		return ""
	}
	return fmt.Sprintf("needs %s of memory, but this worker accepts at most %s", atLeast(size+size/5), atMost(limit))
}

// What is needed is rounded up and what there is down, so that two amounts that
// differ never read the same.
func atLeast(n uint64) string { return fmt.Sprintf("%.1f GB", math.Ceil(float64(n)/1e8)/10) }
func atMost(n uint64) string  { return fmt.Sprintf("%.1f GB", math.Floor(float64(n)/1e8)/10) }
