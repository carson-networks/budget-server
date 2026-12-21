package settings

import "time"

// instanceNamespaceSync is stored as-is in instance_settings.namespace; never rename without a migration.
const instanceNamespaceSync = "sync"

// ProviderSyncSettings holds automatic scheduled sync configuration for a single sync provider.
type ProviderSyncSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
	TimeoutMinutes  int  `json:"timeout_minutes"`
}

// Interval returns IntervalMinutes as a time.Duration.
func (s ProviderSyncSettings) Interval() time.Duration {
	return time.Duration(s.IntervalMinutes) * time.Minute
}

// Timeout returns TimeoutMinutes as a time.Duration.
func (s ProviderSyncSettings) Timeout() time.Duration {
	return time.Duration(s.TimeoutMinutes) * time.Minute
}

// SyncSettings holds instance-level automatic scheduled sync configuration keyed by provider.
type SyncSettings struct {
	Plaid ProviderSyncSettings `json:"plaid"`
}
