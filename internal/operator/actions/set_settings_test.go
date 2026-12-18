package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
)

func TestSetInstanceSettings_Upserts(t *testing.T) {
	w := storage.NewWriterForTest()
	m := w.Settings.(*storage.MockISettingsWriter)
	m.On("UpsertInstance", mock.Anything, "sync", []byte(`{"enabled":true}`)).Return(nil).Once()

	action := &SetInstanceSettings{Namespace: "sync", Value: []byte(`{"enabled":true}`)}
	require.NoError(t, action.Perform(context.Background(), w))
	m.AssertExpectations(t)
}

func TestSetInstanceSettings_PropagatesStoreError(t *testing.T) {
	w := storage.NewWriterForTest()
	m := w.Settings.(*storage.MockISettingsWriter)
	m.On("UpsertInstance", mock.Anything, "sync", mock.Anything).Return(errors.New("upsert failed")).Once()

	action := &SetInstanceSettings{Namespace: "sync", Value: []byte(`{}`)}
	require.Error(t, action.Perform(context.Background(), w))
	m.AssertExpectations(t)
}

func TestSetUserSettings_Upserts(t *testing.T) {
	userID := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	w := storage.NewWriterForTest()
	m := w.Settings.(*storage.MockISettingsWriter)
	m.On("UpsertUser", mock.Anything, userID, "ui", []byte(`{"a":1}`)).Return(nil).Once()

	action := &SetUserSettings{UserID: userID, Namespace: "ui", Value: []byte(`{"a":1}`)}
	require.NoError(t, action.Perform(context.Background(), w))
	m.AssertExpectations(t)
}

func TestSetUserSettings_PropagatesStoreError(t *testing.T) {
	w := storage.NewWriterForTest()
	m := w.Settings.(*storage.MockISettingsWriter)
	m.On("UpsertUser", mock.Anything, mock.Anything, "ui", mock.Anything).Return(errors.New("upsert failed")).Once()

	action := &SetUserSettings{UserID: uuid.Must(uuid.NewV4()), Namespace: "ui", Value: []byte(`{}`)}
	require.Error(t, action.Perform(context.Background(), w))
	m.AssertExpectations(t)
}
