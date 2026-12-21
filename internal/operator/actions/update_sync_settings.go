package actions

import (
	"context"
	"errors"
	"fmt"

	"github.com/carson-networks/budget-server/internal/settings"
	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// ErrInvalidSyncSettings wraps validation failures returned by UpdateSyncSettings.
var ErrInvalidSyncSettings = errors.New("invalid sync settings")

const (
	minSyncIntervalMinutes = 60
	minSyncTimeoutMinutes  = 1
	maxSyncTimeoutMinutes  = 60
)

// UpdateSyncSettings validates and replaces instance sync settings, then notifies subscribers on commit.
type UpdateSyncSettings struct {
	IAction
	Settings settingsstore.SyncSettings
	Notifier *settings.Notifier
}

func validateProviderSyncSettings(cfg settingsstore.ProviderSyncSettings) error {
	if cfg.IntervalMinutes < minSyncIntervalMinutes {
		return fmt.Errorf("%w: interval_minutes must be at least %d", ErrInvalidSyncSettings, minSyncIntervalMinutes)
	}
	if cfg.TimeoutMinutes < minSyncTimeoutMinutes || cfg.TimeoutMinutes > maxSyncTimeoutMinutes {
		return fmt.Errorf("%w: timeout_minutes must be between %d and %d", ErrInvalidSyncSettings, minSyncTimeoutMinutes, maxSyncTimeoutMinutes)
	}
	if cfg.TimeoutMinutes >= cfg.IntervalMinutes {
		return fmt.Errorf("%w: timeout_minutes must be less than interval_minutes", ErrInvalidSyncSettings)
	}
	return nil
}

func (a *UpdateSyncSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	if err := validateProviderSyncSettings(a.Settings.Plaid); err != nil {
		return fmt.Errorf("plaid: %w", err)
	}
	return writer.InstanceSettings.UpdateSync(ctx, a.Settings)
}

func (a *UpdateSyncSettings) AfterCommit() {
	a.Notifier.NotifySync()
}
