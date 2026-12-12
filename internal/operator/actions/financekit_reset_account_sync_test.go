package actions

import (
	"context"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
)

func TestFinanceKitResetAccountSync_Success(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, _ := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLinkForUpdate", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           uuid.Must(uuid.NewV4()),
		APIKeyID:            keyID,
		TransactionToken:    []byte("tok"),
		SyncVersion:         3,
	}, nil)
	mockFK.On("ResetAccountSyncState", mock.Anything, fkID).Return(int64(4), nil)

	action := &FinanceKitResetAccountSync{
		FinanceKitAccountID: fkID,
		APIKeyID:            keyID,
	}
	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int64(4), action.SyncVersion)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitResetAccountSync_NotFound(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	w, _, _, mockFK, _ := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLinkForUpdate", mock.Anything, fkID).Return(nil, nil)

	action := &FinanceKitResetAccountSync{
		FinanceKitAccountID: fkID,
		APIKeyID:            uuid.Must(uuid.NewV4()),
	}
	assert.ErrorIs(t, action.Perform(context.Background(), w), ErrFinanceKitLinkNotFound)
	mockFK.AssertNotCalled(t, "ResetAccountSyncState")
}

func TestFinanceKitResetAccountSync_OwnedByAnotherKeyRejected(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLinkForUpdate", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           uuid.Must(uuid.NewV4()),
		APIKeyID:            ownerKeyID,
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{
		ID:   ownerKeyID,
		Name: "Phone A",
	}, nil)

	action := &FinanceKitResetAccountSync{
		FinanceKitAccountID: fkID,
		APIKeyID:            callerKeyID,
	}
	err := action.Perform(context.Background(), w)
	require.Error(t, err)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Phone A", ownedErr.OwnerKeyName)
	mockFK.AssertNotCalled(t, "ResetAccountSyncState")
}

func TestFinanceKitResetAccountSync_InactiveDeviceLinkSameKeyRejected(t *testing.T) {
	oldFKID := uuid.Must(uuid.NewV4())
	newFKID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())
	sharedKeyID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLinkForUpdate", mock.Anything, oldFKID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: oldFKID,
		AccountID:           accID,
		APIKeyID:            sharedKeyID,
		Inactive:            true,
	}, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{FinanceKitAccountID: oldFKID, AccountID: accID, APIKeyID: sharedKeyID, Inactive: true},
		{FinanceKitAccountID: newFKID, AccountID: accID, APIKeyID: sharedKeyID, Inactive: false},
	}, nil)
	mockKeys.On("FindByID", mock.Anything, sharedKeyID).Return(&apikeystore.APIKey{
		ID:   sharedKeyID,
		Name: "My iPhone",
	}, nil)

	action := &FinanceKitResetAccountSync{
		FinanceKitAccountID: oldFKID,
		APIKeyID:            sharedKeyID,
	}
	err := action.Perform(context.Background(), w)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "My iPhone", ownedErr.OwnerKeyName)
	mockFK.AssertNotCalled(t, "ResetAccountSyncState")
}
