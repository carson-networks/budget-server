package settings_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestValidateSyncSettings(t *testing.T) {
	tests := []struct {
		name     string
		enabled  bool
		interval int
		timeout  int
		wantErr  bool
	}{
		{name: "default valid", interval: 360, timeout: 5},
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
			err := settings.ValidateSyncSettings(settingsstore.SyncSettings{
				Enabled:         tt.enabled,
				IntervalMinutes: tt.interval,
				TimeoutMinutes:  tt.timeout,
			})
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, settings.ErrInvalid)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestUpdateSyncSettings_InvalidDoesNotRunOrNotify(t *testing.T) {
	op := operator.NewMockIProcessor(t)
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	err := settings.UpdateSyncSettings(context.Background(), op, n, settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 14,
		TimeoutMinutes:  5,
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, settings.ErrInvalid)
	assert.Equal(t, 0, pending(ch))
}

func TestUpdateSyncSettings_OperatorErrorDoesNotNotify(t *testing.T) {
	cfg := settingsstore.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 5}
	opErr := errors.New("db down")

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{Settings: cfg}).Return(opErr).Once()

	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	err := settings.UpdateSyncSettings(context.Background(), op, n, cfg)
	assert.ErrorIs(t, err, opErr)
	assert.Equal(t, 0, pending(ch))
}

func TestUpdateSyncSettings_ValidSavesAndNotifies(t *testing.T) {
	cfg := settingsstore.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 5}

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{Settings: cfg}).Return(nil).Once()

	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	err := settings.UpdateSyncSettings(context.Background(), op, n, cfg)
	require.NoError(t, err)
	assert.Equal(t, 1, pending(ch))
}

func TestUpdateSyncSettings_TwoSavesBeforeReadCollapseToOne(t *testing.T) {
	cfg1 := settingsstore.SyncSettings{Enabled: true, IntervalMinutes: 60, TimeoutMinutes: 5}
	cfg2 := settingsstore.SyncSettings{Enabled: false, IntervalMinutes: 120, TimeoutMinutes: 10}

	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{Settings: cfg1}).Return(nil).Once()
	op.EXPECT().Process(mock.Anything, &actions.UpdateSyncSettings{Settings: cfg2}).Return(nil).Once()

	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	require.NoError(t, settings.UpdateSyncSettings(context.Background(), op, n, cfg1))
	require.NoError(t, settings.UpdateSyncSettings(context.Background(), op, n, cfg2))
	assert.Equal(t, 1, pending(ch))
}
