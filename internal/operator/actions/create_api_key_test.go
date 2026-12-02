package actions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

func TestCreateAPIKey_CreatesAndSetsResult(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	keyID := uuid.Must(uuid.NewV4())
	keyHash := []byte("sha256-digest-bytes")
	expected := &apikeystore.APIKey{
		ID:        keyID,
		Name:      "Test iPhone",
		CreatedAt: now,
	}

	w := storage.NewWriterForTest()
	mockKeys := w.APIKeys.(*storage.MockIAPIKeyWriter)
	mockKeys.On("Create", mock.Anything, &apikeystore.APIKeyCreate{
		Name:    "Test iPhone",
		KeyHash: keyHash,
	}).Return(expected, nil).Once()

	action := &CreateAPIKey{
		Name:    "Test iPhone",
		KeyHash: keyHash,
	}
	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, expected, action.Created)
	mockKeys.AssertExpectations(t)
}

func TestCreateAPIKey_PropagatesStoreError(t *testing.T) {
	w := storage.NewWriterForTest()
	mockKeys := w.APIKeys.(*storage.MockIAPIKeyWriter)
	mockKeys.On("Create", mock.Anything, mock.AnythingOfType("*apikey.APIKeyCreate")).
		Return(nil, errors.New("insert failed")).Once()

	action := &CreateAPIKey{
		Name:    "Test iPhone",
		KeyHash: []byte("sha256-digest-bytes"),
	}
	require.Error(t, action.Perform(context.Background(), w))
	assert.Nil(t, action.Created)
	mockKeys.AssertExpectations(t)
}
