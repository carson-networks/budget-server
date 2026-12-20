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
		{name: "default", interval: 360, timeout: 5},
		{name: "min interval", interval: 60, timeout: 5},
		{name: "large interval one week", interval: 10080, timeout: 5},
		{name: "large interval thirty days", interval: 43200, timeout: 5},
		{name: "min timeout", interval: 360, timeout: 1},
		{name: "max timeout", interval: 360, timeout: 60},
		{name: "max timeout just below interval", interval: 61, timeout: 60},
		{name: "enabled valid", enabled: true, interval: 360, timeout: 5},
		{name: "zero interval", interval: 0, timeout: 5, wantErr: true},
		{name: "interval below min", interval: 59, timeout: 5, wantErr: true},
		{name: "negative interval", interval: -1, timeout: 5, wantErr: true},
		{name: "invalid interval while disabled", enabled: false, interval: 59, timeout: 5, wantErr: true},
		{name: "zero timeout", interval: 360, timeout: 0, wantErr: true},
		{name: "timeout above max", interval: 360, timeout: 61, wantErr: true},
		{name: "negative timeout", interval: 360, timeout: -1, wantErr: true},
		{name: "timeout equals interval", interval: 60, timeout: 60, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wt := storage.NewWriterForTest()
			mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
			if !tt.wantErr {
				mockSettings.EXPECT().UpdateSync(mock.Anything, settingsstore.SyncSettings{
					Enabled:         tt.enabled,
					IntervalMinutes: tt.interval,
					TimeoutMinutes:  tt.timeout,
				}).Return(nil).Once()
			}

			action := &UpdateSyncSettings{
				Enabled:         tt.enabled,
				IntervalMinutes: tt.interval,
				TimeoutMinutes:  tt.timeout,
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

func TestUpdateSyncSettings_UpdatesWithoutNotifyingUntilAfterCommit(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	wt := storage.NewWriterForTest()
	mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
	mockSettings.EXPECT().UpdateSync(mock.Anything, settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	}).Return(nil).Once()

	action := &UpdateSyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
		Notifier:        n,
	}
	require.NoError(t, action.Perform(context.Background(), wt))
	assert.Equal(t, 0, drainPending(ch))
	mockSettings.AssertExpectations(t)
}

func TestUpdateSyncSettings_PropagatesStoreError(t *testing.T) {
	cfg := settingsstore.DefaultSyncSettings()
	updateErr := errors.New("update failed")
	wt := storage.NewWriterForTest()
	mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
	mockSettings.EXPECT().UpdateSync(mock.Anything, cfg).Return(updateErr).Once()

	action := &UpdateSyncSettings{
		Enabled:         cfg.Enabled,
		IntervalMinutes: cfg.IntervalMinutes,
		TimeoutMinutes:  cfg.TimeoutMinutes,
	}
	assert.ErrorIs(t, action.Perform(context.Background(), wt), updateErr)
	mockSettings.AssertExpectations(t)
}

func TestUpdateSyncSettings_AfterCommitNotifiesSubscriber(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	action := &UpdateSyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
		Notifier:        n,
	}
	action.AfterCommit()
	assert.Equal(t, 1, drainPending(ch))
}

func TestUpdateSyncSettings_AfterCommitWithNilNotifierDoesNotPanic(t *testing.T) {
	action := &UpdateSyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	}
	assert.NotPanics(t, func() {
		action.AfterCommit()
	})
}
