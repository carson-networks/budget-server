package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func TestUpdateSyncSettings_Updates(t *testing.T) {
	cfg := settingsstore.SyncSettings{
		Enabled:         true,
		IntervalMinutes: 60,
		TimeoutMinutes:  5,
	}
	wt := storage.NewWriterForTest()
	mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
	mockSettings.EXPECT().UpdateSync(mock.Anything, cfg).Return(nil).Once()

	action := &UpdateSyncSettings{Settings: cfg}
	require.NoError(t, action.Perform(context.Background(), wt))
	mockSettings.AssertExpectations(t)
}

func TestUpdateSyncSettings_PropagatesStoreError(t *testing.T) {
	cfg := settingsstore.DefaultSyncSettings()
	updateErr := errors.New("update failed")
	wt := storage.NewWriterForTest()
	mockSettings := wt.InstanceSettings.(*storage.MockIInstanceSettingsWriter)
	mockSettings.EXPECT().UpdateSync(mock.Anything, cfg).Return(updateErr).Once()

	action := &UpdateSyncSettings{Settings: cfg}
	assert.ErrorIs(t, action.Perform(context.Background(), wt), updateErr)
	mockSettings.AssertExpectations(t)
}
