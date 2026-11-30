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

func TestFinanceKitUnlinkAccount_DeletesCallersLink(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, _ := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           uuid.Must(uuid.NewV4()),
		APIKeyID:            keyID,
	}, nil)
	mockFK.On("DeleteAccountLink", mock.Anything, fkID).Return(nil)

	action := &FinanceKitUnlinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            keyID,
	}
	require.NoError(t, action.Perform(context.Background(), w))
	mockFK.AssertExpectations(t)
}

func TestFinanceKitUnlinkAccount_NotFound(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	w, _, _, mockFK, _ := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(nil, nil)

	action := &FinanceKitUnlinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            uuid.Must(uuid.NewV4()),
	}
	assert.ErrorIs(t, action.Perform(context.Background(), w), ErrFinanceKitLinkNotFound)
	mockFK.AssertNotCalled(t, "DeleteAccountLink")
}

func TestFinanceKitUnlinkAccount_OwnedByAnotherKeyRejected(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           uuid.Must(uuid.NewV4()),
		APIKeyID:            ownerKeyID,
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{
		ID:   ownerKeyID,
		Name: "Phone A",
	}, nil)

	action := &FinanceKitUnlinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            callerKeyID,
	}
	err := action.Perform(context.Background(), w)
	require.Error(t, err)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Phone A", ownedErr.OwnerKeyName)
	mockFK.AssertNotCalled(t, "DeleteAccountLink")
}
