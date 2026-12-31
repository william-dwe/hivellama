package usecase

import (
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
)

type UsageUsecase interface {
	Record(entity.Request)
	// Usage covers the last days, today included.
	Usage(days int) entity.Usage
	// Clear forgets everything recorded.
	Clear() error
	// CountStreams says whether to ask for the token counts of streams.
	CountStreams() bool
	// Flush writes what was recorded since the last one.
	Flush()
}

const (
	usageRecent = 50
)

type UsageUsecaseImpl struct {
	repo     file_repository.UsageRepository
	settings file_repository.SettingsRepository // nil: the defaults
	now      func() time.Time

	mu    sync.Mutex
	usage entity.Usage
	dirty bool
}

func NewUsageUsecase(r file_repository.UsageRepository, s file_repository.SettingsRepository, now func() time.Time) *UsageUsecaseImpl {
	if now == nil {
		now = time.Now
	}
	usage, err := r.Load()
	if err != nil {
		slog.Warn("usage history not read, starting empty", "error", err)
		usage = entity.Usage{}
	}
	return &UsageUsecaseImpl{repo: r, settings: s, now: now, usage: usage}
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

func (u *UsageUsecaseImpl) Record(q entity.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	q.Time = u.now().UTC().Truncate(time.Second)
	u.dirty = true
	u.usage.Recent = append([]entity.Request{q}, u.usage.Recent...)
	u.usage.Recent = u.usage.Recent[:min(len(u.usage.Recent), usageRecent)]

	d := day(q.Time)
	i := slices.IndexFunc(u.usage.Totals, func(t entity.UsageTotal) bool {
		return t.Day == d && t.Model == q.Model && t.Worker == q.Worker && t.Key == q.Key
	})
	if i < 0 {
		oldest := day(q.Time.AddDate(0, 0, 1-settingsFrom(u.settings).UsageDays))
		u.usage.Totals = slices.DeleteFunc(u.usage.Totals, func(t entity.UsageTotal) bool { return t.Day < oldest })
		u.usage.Totals = append(u.usage.Totals, entity.UsageTotal{Day: d, Model: q.Model, Worker: q.Worker, Key: q.Key})
		i = len(u.usage.Totals) - 1
	}
	t := &u.usage.Totals[i]
	t.Requests++
	if q.Status >= 400 {
		t.Errors++
	}
	t.PromptTokens += q.PromptTokens
	t.CompletionTokens += q.CompletionTokens
	if q.CompletionTokens > 0 && q.GenerateMS > 0 {
		t.SpeedTokens += q.CompletionTokens
		t.SpeedMS += q.GenerateMS
	}
}

func (u *UsageUsecaseImpl) Usage(days int) entity.Usage {
	u.mu.Lock()
	defer u.mu.Unlock()
	days = min(max(days, 1), settingsFrom(u.settings).UsageDays)
	oldest := day(u.now().AddDate(0, 0, 1-days))
	out := entity.Usage{Totals: []entity.UsageTotal{}, Recent: append([]entity.Request{}, u.usage.Recent...)}
	for _, t := range u.usage.Totals {
		if t.Day >= oldest {
			out.Totals = append(out.Totals, t)
		}
	}
	return out
}

func (u *UsageUsecaseImpl) Flush() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.dirty {
		return
	}
	if err := u.repo.Save(u.usage); err != nil {
		slog.Warn("usage history not saved", "error", err)
		return
	}
	u.dirty = false
}

func (u *UsageUsecaseImpl) Clear() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.usage, u.dirty = entity.Usage{}, false
	return u.repo.Save(u.usage)
}

func (u *UsageUsecaseImpl) CountStreams() bool { return settingsFrom(u.settings).CountStreamTokens }
