package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// testUserNamespace stands in for a user namespace until a real one exists.
const testUserNamespace settingsstore.UserNamespace = "test_user"

func TestSetUserSettings_Upserts(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	w := storage.NewWriterForTest()
	mockSettings := w.Settings.(*storage.MockISettingsWriter)
	mockSettings.EXPECT().UpsertUser(mock.Anything, userID, testUserNamespace, []byte(`{"a":1}`)).Return(nil).Once()

	action := &SetUserSettings{UserID: userID, Namespace: testUserNamespace, Value: []byte(`{"a":1}`)}
	require.NoError(t, action.Perform(context.Background(), w))
	mockSettings.AssertExpectations(t)
}

func TestSetUserSettings_PropagatesStoreError(t *testing.T) {
	upsertErr := errors.New("upsert failed")
	w := storage.NewWriterForTest()
	mockSettings := w.Settings.(*storage.MockISettingsWriter)
	mockSettings.EXPECT().UpsertUser(mock.Anything, mock.Anything, testUserNamespace, mock.Anything).Return(upsertErr).Once()

	action := &SetUserSettings{UserID: uuid.Must(uuid.NewV4()), Namespace: testUserNamespace, Value: []byte(`{}`)}
	assert.ErrorIs(t, action.Perform(context.Background(), w), upsertErr)
	mockSettings.AssertExpectations(t)
}
