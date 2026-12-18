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

func TestSetInstanceSettings_Upserts(t *testing.T) {
	w := storage.NewWriterForTest()
	mockSettings := w.Settings.(*storage.MockISettingsWriter)
	mockSettings.EXPECT().UpsertInstance(mock.Anything, settingsstore.InstanceNamespace_Sync, []byte(`{"enabled":true}`)).Return(nil).Once()

	action := &SetInstanceSettings{Namespace: settingsstore.InstanceNamespace_Sync, Value: []byte(`{"enabled":true}`)}
	require.NoError(t, action.Perform(context.Background(), w))
	mockSettings.AssertExpectations(t)
}

func TestSetInstanceSettings_PropagatesStoreError(t *testing.T) {
	upsertErr := errors.New("upsert failed")
	w := storage.NewWriterForTest()
	mockSettings := w.Settings.(*storage.MockISettingsWriter)
	mockSettings.EXPECT().UpsertInstance(mock.Anything, settingsstore.InstanceNamespace_Sync, mock.Anything).Return(upsertErr).Once()

	action := &SetInstanceSettings{Namespace: settingsstore.InstanceNamespace_Sync, Value: []byte(`{}`)}
	assert.ErrorIs(t, action.Perform(context.Background(), w), upsertErr)
	mockSettings.AssertExpectations(t)
}
