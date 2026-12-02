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

func TestRevokeAPIKey_RevokesActiveKey(t *testing.T) {
	keyID := uuid.Must(uuid.NewV4())
	revokedAt := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)

	w := storage.NewWriterForTest()
	mockKeys := w.APIKeys.(*storage.MockIAPIKeyWriter)
	mockKeys.On("FindByID", mock.Anything, keyID).Return(&apikeystore.APIKey{
		ID:        keyID,
		Name:      "Test iPhone",
		CreatedAt: revokedAt.Add(-time.Hour),
	}, nil).Once()
	mockKeys.On("Revoke", mock.Anything, keyID, revokedAt).Return(nil).Once()

	action := &RevokeAPIKey{
		ID:        keyID,
		RevokedAt: revokedAt,
	}
	require.NoError(t, action.Perform(context.Background(), w))
	mockKeys.AssertExpectations(t)
}

func TestRevokeAPIKey_NotFound(t *testing.T) {
	keyID := uuid.Must(uuid.NewV4())

	w := storage.NewWriterForTest()
	mockKeys := w.APIKeys.(*storage.MockIAPIKeyWriter)
	mockKeys.On("FindByID", mock.Anything, keyID).Return(nil, nil).Once()

	action := &RevokeAPIKey{
		ID:        keyID,
		RevokedAt: time.Now().UTC(),
	}
	assert.ErrorIs(t, action.Perform(context.Background(), w), ErrAPIKeyNotFound)
	mockKeys.AssertNotCalled(t, "Revoke")
}

func TestRevokeAPIKey_AlreadyRevoked(t *testing.T) {
	keyID := uuid.Must(uuid.NewV4())
	priorRevoke := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	w := storage.NewWriterForTest()
	mockKeys := w.APIKeys.(*storage.MockIAPIKeyWriter)
	mockKeys.On("FindByID", mock.Anything, keyID).Return(&apikeystore.APIKey{
		ID:        keyID,
		Name:      "Old iPhone",
		CreatedAt: priorRevoke.Add(-time.Hour),
		RevokedAt: &priorRevoke,
	}, nil).Once()

	action := &RevokeAPIKey{
		ID:        keyID,
		RevokedAt: time.Now().UTC(),
	}
	assert.ErrorIs(t, action.Perform(context.Background(), w), ErrAPIKeyAlreadyRevoked)
	mockKeys.AssertNotCalled(t, "Revoke")
}

func TestRevokeAPIKey_FindError(t *testing.T) {
	keyID := uuid.Must(uuid.NewV4())

	w := storage.NewWriterForTest()
	mockKeys := w.APIKeys.(*storage.MockIAPIKeyWriter)
	mockKeys.On("FindByID", mock.Anything, keyID).Return(nil, errors.New("db error")).Once()

	action := &RevokeAPIKey{
		ID:        keyID,
		RevokedAt: time.Now().UTC(),
	}
	require.Error(t, action.Perform(context.Background(), w))
	mockKeys.AssertNotCalled(t, "Revoke")
}
