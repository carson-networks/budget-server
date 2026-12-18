package settings

import "time"

// instanceNamespaceSync is stored as-is in instance_settings.namespace; never rename without a migration.
const instanceNamespaceSync = "sync"

// SyncSettings holds instance-level automatic scheduled sync configuration.
type SyncSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
	TimeoutMinutes  int  `json:"timeout_minutes"`
}

// DefaultSyncSettings returns the defaults used when no sync settings row exists or fields are omitted.
func DefaultSyncSettings() SyncSettings {
	return SyncSettings{
		Enabled:         false,
		IntervalMinutes: 360,
		TimeoutMinutes:  5,
	}
}

// Interval returns IntervalMinutes as a time.Duration.
func (s SyncSettings) Interval() time.Duration {
	return time.Duration(s.IntervalMinutes) * time.Minute
}

// Timeout returns TimeoutMinutes as a time.Duration.
func (s SyncSettings) Timeout() time.Duration {
	return time.Duration(s.TimeoutMinutes) * time.Minute
}
