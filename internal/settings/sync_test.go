package settings_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestDefaultSyncSettings(t *testing.T) {
	d := settings.DefaultSyncSettings()
	assert.Equal(t, settings.SyncSettings{Enabled: false, IntervalMinutes: 360, TimeoutMinutes: 5}, d)
	assert.Equal(t, settingsstore.InstanceNamespace_Sync, d.Namespace())
	assert.NoError(t, d.Validate())
}

func TestSyncSettings_Durations(t *testing.T) {
	s := settings.SyncSettings{IntervalMinutes: 360, TimeoutMinutes: 5}
	assert.Equal(t, 6*time.Hour, s.Interval())
	assert.Equal(t, 5*time.Minute, s.Timeout())
}

func TestSyncSettings_Validate(t *testing.T) {
	tests := []struct {
		name     string
		enabled  bool
		interval int
		timeout  int
		wantErr  bool
	}{
		{name: "min interval", interval: 15, timeout: 5},
		{name: "max interval", interval: 10080, timeout: 5},
		{name: "min timeout", interval: 360, timeout: 1},
		{name: "max timeout", interval: 360, timeout: 60},
		{name: "enabled valid", enabled: true, interval: 360, timeout: 5},
		{name: "zero interval", interval: 0, timeout: 5, wantErr: true},
		{name: "interval below min", interval: 14, timeout: 5, wantErr: true},
		{name: "interval above max", interval: 10081, timeout: 5, wantErr: true},
		{name: "negative interval", interval: -1, timeout: 5, wantErr: true},
		{name: "invalid interval while disabled", enabled: false, interval: 14, timeout: 5, wantErr: true},
		{name: "zero timeout", interval: 360, timeout: 0, wantErr: true},
		{name: "timeout above max", interval: 360, timeout: 61, wantErr: true},
		{name: "negative timeout", interval: 360, timeout: -1, wantErr: true},
		{name: "timeout equals interval", interval: 30, timeout: 30, wantErr: true},
		{name: "timeout above interval", interval: 15, timeout: 20, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := settings.SyncSettings{Enabled: tt.enabled, IntervalMinutes: tt.interval, TimeoutMinutes: tt.timeout}.Validate()
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, settings.ErrInvalid)
				return
			}
			assert.NoError(t, err)
		})
	}
}
