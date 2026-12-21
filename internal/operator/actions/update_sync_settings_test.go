package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/settings"
	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func drainPending(ch <-chan struct{}) int {
	n := 0
	for {
		select {
		case <-ch:
			n++
		default:
			return n
		}
	}
}

func TestUpdateSyncSettings_Validation(t *testing.T) {
	tests := []struct {
		name     string
		enabled  bool
		interval int
		timeout  int
		wantErr  bool
	}{
		{name: "disabled empty", interval: 0, timeout: 0},
		{name: "disabled with only interval", interval: 360, timeout: 0},
		{name: "disabled with only timeout", interval: 0, timeout: 5},
		{name: "disabled with valid schedule", interval: 360, timeout: 5},
		{name: "min interval", enabled: true, interval: 60, timeout: 5},
		{name: "large interval thirty days", enabled: true, interval: 43200, timeout: 5},
		{name: "min timeout", enabled: true, interval: 360, timeout: 1},
		{name: "max timeout", enabled: true, interval: 360, timeout: 60},
		{name: "max timeout just below interval", enabled: true, interval: 61, timeout: 60},
		{name: "enabled valid", enabled: true, interval: 360, timeout: 5},
		{name: "enabled with zero interval and timeout", enabled: true, interval: 0, timeout: 0, wantErr: true},
		{name: "enabled with zero interval", enabled: true, interval: 0, timeout: 5, wantErr: true},
		{name: "enabled with zero timeout", enabled: true, interval: 360, timeout: 0, wantErr: true},
		{name: "interval below min while disabled", enabled: false, interval: 59, timeout: 5, wantErr: true},
		{name: "interval below min while enabled", enabled: true, interval: 59, timeout: 5, wantErr: true},
		{name: "negative interval while disabled", enabled: false, interval: -1, timeout: 0, wantErr: true},
		{name: "negative interval while enabled", enabled: true, interval: -1, timeout: 5, wantErr: true},
		{name: "timeout above max while disabled", enabled: false, interval: 0, timeout: 61, wantErr: true},
		{name: "timeout above max while enabled", enabled: true, interval: 360, timeout: 61, wantErr: true},
		{name: "negative timeout while disabled", enabled: false, interval: 0, timeout: -1, wantErr: true},
		{name: "negative timeout while enabled", enabled: true, interval: 360, timeout: -1, wantErr: true},
		{name: "timeout equals interval while disabled", enabled: false, interval: 60, timeout: 60, wantErr: true},
		{name: "timeout equals interval while enabled", enabled: true, interval: 60, timeout: 60, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := settingsstore.SyncSettings{
				Plaid: settingsstore.ProviderSyncSettings{
					Enabled:         tt.enabled,
					IntervalMinutes: tt.interval,
					TimeoutMinutes:  tt.timeout,
				},
			}
			wt := storage.NewWriterForTest()
			mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
			if !tt.wantErr {
				mockSettings.EXPECT().UpdateSync(mock.Anything, cfg).Return(nil).Once()
			}

			action := &UpdateSyncSettings{
				Settings: cfg,
			}
			err := action.Perform(context.Background(), wt)
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrInvalidSyncSettings)
				mockSettings.AssertNotCalled(t, "UpdateSync")
				return
			}
			require.NoError(t, err)
			mockSettings.AssertExpectations(t)
		})
	}
}

func TestUpdateSyncSettings_PerformAndAfterCommit(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	cfg := settingsstore.SyncSettings{
		Plaid: settingsstore.ProviderSyncSettings{
			Enabled:         true,
			IntervalMinutes: 60,
			TimeoutMinutes:  5,
		},
	}
	wt := storage.NewWriterForTest()
	mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
	mockSettings.EXPECT().UpdateSync(mock.Anything, cfg).Return(nil).Once()

	action := &UpdateSyncSettings{
		Settings: cfg,
		Notifier: n,
	}
	require.NoError(t, action.Perform(context.Background(), wt))
	mockSettings.AssertExpectations(t)
	assert.Equal(t, 0, drainPending(ch))

	action.AfterCommit()
	assert.Equal(t, 1, drainPending(ch))
}

func TestUpdateSyncSettings_PropagatesStoreError(t *testing.T) {
	cfg := settingsstore.SyncSettings{
		Plaid: settingsstore.ProviderSyncSettings{
			IntervalMinutes: 360,
			TimeoutMinutes:  5,
		},
	}
	updateErr := errors.New("update failed")
	wt := storage.NewWriterForTest()
	mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
	mockSettings.EXPECT().UpdateSync(mock.Anything, cfg).Return(updateErr).Once()

	action := &UpdateSyncSettings{
		Settings: cfg,
	}
	assert.ErrorIs(t, action.Perform(context.Background(), wt), updateErr)
	mockSettings.AssertExpectations(t)
}

func TestUpdateSyncSettings_NilNotifierSafe(t *testing.T) {
	action := &UpdateSyncSettings{
		Settings: settingsstore.SyncSettings{},
	}
	assert.NotPanics(t, action.AfterCommit)
}
