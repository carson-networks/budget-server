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
	minSyncIntervalMinutes = 15
	maxSyncIntervalMinutes = 10080 // one week
	minSyncTimeoutMinutes  = 1
	maxSyncTimeoutMinutes  = 60
)

// UpdateSyncSettings validates and replaces instance sync settings, then notifies subscribers on commit.
type UpdateSyncSettings struct {
	IAction
	Enabled         bool
	IntervalMinutes int
	TimeoutMinutes  int
	Notifier        *settings.Notifier
}

func (a *UpdateSyncSettings) validate() error {
	if a.IntervalMinutes < minSyncIntervalMinutes || a.IntervalMinutes > maxSyncIntervalMinutes {
		return fmt.Errorf("%w: interval_minutes must be between %d and %d", ErrInvalidSyncSettings, minSyncIntervalMinutes, maxSyncIntervalMinutes)
	}
	if a.TimeoutMinutes < minSyncTimeoutMinutes || a.TimeoutMinutes > maxSyncTimeoutMinutes {
		return fmt.Errorf("%w: timeout_minutes must be between %d and %d", ErrInvalidSyncSettings, minSyncTimeoutMinutes, maxSyncTimeoutMinutes)
	}
	if a.TimeoutMinutes >= a.IntervalMinutes {
		return fmt.Errorf("%w: timeout_minutes must be less than interval_minutes", ErrInvalidSyncSettings)
	}
	return nil
}

func (a *UpdateSyncSettings) Perform(ctx context.Context, writer *storage.Writer) error {
	if err := a.validate(); err != nil {
		return err
	}
	return writer.InstanceSettings.UpdateSync(ctx, settingsstore.SyncSettings{
		Enabled:         a.Enabled,
		IntervalMinutes: a.IntervalMinutes,
		TimeoutMinutes:  a.TimeoutMinutes,
	})
}

func (a *UpdateSyncSettings) AfterCommit() {
	a.Notifier.NotifySync()
}
