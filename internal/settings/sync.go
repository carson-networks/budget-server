package settings

import (
	"context"
	"errors"
	"fmt"

	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// ErrInvalid wraps validation failures returned by setting validators.
var ErrInvalid = errors.New("invalid setting")

const (
	minSyncIntervalMinutes = 15
	maxSyncIntervalMinutes = 10080 // one week
	minSyncTimeoutMinutes  = 1
	maxSyncTimeoutMinutes  = 60
)

// ValidateSyncSettings bounds the interval even when disabled so a typo cannot hammer Plaid later,
// and keeps each run shorter than the interval.
func ValidateSyncSettings(s settingsstore.SyncSettings) error {
	if s.IntervalMinutes < minSyncIntervalMinutes || s.IntervalMinutes > maxSyncIntervalMinutes {
		return fmt.Errorf("%w: interval_minutes must be between %d and %d", ErrInvalid, minSyncIntervalMinutes, maxSyncIntervalMinutes)
	}
	if s.TimeoutMinutes < minSyncTimeoutMinutes || s.TimeoutMinutes > maxSyncTimeoutMinutes {
		return fmt.Errorf("%w: timeout_minutes must be between %d and %d", ErrInvalid, minSyncTimeoutMinutes, maxSyncTimeoutMinutes)
	}
	if s.TimeoutMinutes >= s.IntervalMinutes {
		return fmt.Errorf("%w: timeout_minutes must be less than interval_minutes", ErrInvalid)
	}
	return nil
}

// UpdateSyncSettings validates cfg, persists it through op, and notifies subscribers only after commit succeeds.
func UpdateSyncSettings(ctx context.Context, op operator.IProcessor, notifier *Notifier, cfg settingsstore.SyncSettings) error {
	if err := ValidateSyncSettings(cfg); err != nil {
		return err
	}
	if err := op.Process(ctx, &actions.UpdateSyncSettings{Settings: cfg}); err != nil {
		return err
	}
	notifier.NotifySync()
	return nil
}
