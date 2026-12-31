package usecase

import (
	"log/slog"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
)

// settingsFrom never fails: a missing or broken file means the defaults.
func settingsFrom(r file_repository.SettingsRepository) entity.Settings {
	if r == nil {
		return entity.DefaultSettings()
	}
	s, err := r.Load()
	if err != nil {
		slog.Warn("settings not read, using the defaults", "error", err)
	}
	return s
}

func (u *DashboardUsecaseImpl) Settings() entity.Settings { return settingsFrom(u.SettingsRepo) }

func (u *DashboardUsecaseImpl) SaveSettings(s entity.Settings, source string) error {
	if !s.Valid() || u.SettingsRepo == nil {
		return errorlist.ErrInvalidSettings
	}
	if err := u.SettingsRepo.Save(s); err != nil {
		return err
	}
	slog.Info("settings saved", "from", source)
	return nil
}
