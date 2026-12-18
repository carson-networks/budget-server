package settings

import (
	"fmt"
	"time"

	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

const (
	minSyncIntervalMinutes = 15
	maxSyncIntervalMinutes = 10080 // one week
	minSyncTimeoutMinutes  = 1
	maxSyncTimeoutMinutes  = 60
)

// SyncSettings configures automatic sync. It is the instance namespace settingsstore.InstanceNamespace_Sync.
type SyncSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
	TimeoutMinutes  int  `json:"timeout_minutes"`
}

// DefaultSyncSettings leaves automatic sync off so a fresh stack never polls Plaid.
func DefaultSyncSettings() SyncSettings {
	return SyncSettings{Enabled: false, IntervalMinutes: 360, TimeoutMinutes: 5}
}

func (SyncSettings) Namespace() settingsstore.InstanceNamespace {
	return settingsstore.InstanceNamespace_Sync
}

func (SyncSettings) instanceScope() {}

// Validate bounds the interval even when disabled so a typo cannot hammer Plaid later, and keeps each run shorter than the interval.
func (s SyncSettings) Validate() error {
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

func (s SyncSettings) Interval() time.Duration { return time.Duration(s.IntervalMinutes) * time.Minute }

func (s SyncSettings) Timeout() time.Duration { return time.Duration(s.TimeoutMinutes) * time.Minute }
