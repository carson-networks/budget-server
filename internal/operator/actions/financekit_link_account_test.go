package actions

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

func newFKLinkTestWriter(t *testing.T) (
	*storage.Writer,
	*storage.MockIAccountWriter,
	*storage.MockISyncWriter,
	*storage.MockIFinanceKitWriter,
	*storage.MockIAPIKeyWriter,
) {
	t.Helper()
	w := storage.NewWriterForTest()
	return w,
		w.Account.(*storage.MockIAccountWriter),
		w.Sync.(*storage.MockISyncWriter),
		w.FinanceKit.(*storage.MockIFinanceKitWriter),
		w.APIKeys.(*storage.MockIAPIKeyWriter)
}

func TestFinanceKitLinkAccount_NewAccount_CreatesAccountSyncAndLink(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, mockAccount, mockSync, mockFK, _ := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(nil, nil)
	mockAccount.On("Create", mock.Anything, "Apple Card", account.AccountTypeCreditCards, "apple_card", decimal.Zero).Return(accID, nil)
	mockSync.On("Create", mock.Anything, accID, syncstore.SyncType_FinanceKit).Return(nil)
	mockFK.On("CreateAccountLink", mock.Anything, &fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           accID,
		APIKeyID:            keyID,
		InstitutionName:     "Apple",
		PendingInitialSync:  true,
	}).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            keyID,
		NewAccount: &FinanceKitNewAccount{
			Name:            "Apple Card",
			Type:            account.AccountTypeCreditCards,
			SubType:         "apple_card",
			InstitutionName: "Apple",
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockAccount.AssertExpectations(t)
	mockSync.AssertExpectations(t)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_NewAccount_IdempotentRelinkBySameKey(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, mockAccount, mockSync, mockFK, _ := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           accID,
		APIKeyID:            keyID,
		InstitutionName:     "Apple",
	}, nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            keyID,
		NewAccount: &FinanceKitNewAccount{
			Name:            "Apple Card",
			Type:            account.AccountTypeCreditCards,
			SubType:         "apple_card",
			InstitutionName: "Apple",
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockAccount.AssertNotCalled(t, "Create")
	mockSync.AssertNotCalled(t, "Create")
	mockFK.AssertNotCalled(t, "CreateAccountLink")
}

func TestFinanceKitLinkAccount_SameFKID_OwnedByActiveKeyWithoutTakeOverFails(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           accID,
		APIKeyID:            ownerKeyID,
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{
		ID:   ownerKeyID,
		Name: "Phone A",
	}, nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            callerKeyID,
		NewAccount:          &FinanceKitNewAccount{Name: "Apple Card", Type: account.AccountTypeCreditCards},
		TakeOver:            false,
	}

	err := action.Perform(context.Background(), w)
	require.Error(t, err)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Phone A", ownedErr.OwnerKeyName)
	mockFK.AssertNotCalled(t, "UpdateAccountLinkOwner")
}

func TestFinanceKitLinkAccount_SameFKID_TakeOverReassignsOwner(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, _, _, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           accID,
		APIKeyID:            ownerKeyID,
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{
		ID:   ownerKeyID,
		Name: "Phone A",
	}, nil)
	mockFK.On("UpdateAccountLinkOwner", mock.Anything, fkID, callerKeyID).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            callerKeyID,
		NewAccount:          &FinanceKitNewAccount{Name: "Apple Card", Type: account.AccountTypeCreditCards},
		TakeOver:            true,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_SameFKID_RevokedOwnerClaimedWithoutTakeOver(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())
	revokedAt := time.Now().UTC()

	w, _, _, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkID,
		AccountID:           accID,
		APIKeyID:            ownerKeyID,
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{
		ID:        ownerKeyID,
		Name:      "Old Phone",
		RevokedAt: &revokedAt,
	}, nil)
	mockFK.On("UpdateAccountLinkOwner", mock.Anything, fkID, callerKeyID).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            callerKeyID,
		NewAccount:          &FinanceKitNewAccount{Name: "Apple Card", Type: account.AccountTypeCreditCards},
		TakeOver:            false,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_ExistingAccount_DifferentFKID_TakeOver(t *testing.T) {
	existingFKID := uuid.Must(uuid.NewV4())
	newFKID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, mockAccount, mockSync, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID, Name: "Apple Card"}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{AccountID: accID, SyncType: syncstore.SyncType_FinanceKit}, nil)
	mockFK.On("FindAccountLink", mock.Anything, newFKID).Return(nil, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{
			FinanceKitAccountID: existingFKID,
			AccountID:           accID,
			APIKeyID:            ownerKeyID,
			InstitutionName:     "Apple",
		},
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{ID: ownerKeyID, Name: "Phone A"}, nil)
	mockFK.On("DeactivateAccountLinks", mock.Anything, accID).Return(nil)
	mockFK.On("CreateAccountLink", mock.Anything, &fkstore.AccountLink{
		FinanceKitAccountID: newFKID,
		AccountID:           accID,
		APIKeyID:            callerKeyID,
		InstitutionName:     "Apple",
		NeedsReconcile:      true,
		PendingInitialSync:  true,
	}).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: newFKID,
		APIKeyID:            callerKeyID,
		ExistingAccountID:   accID,
		TakeOver:            true,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_ExistingAccount_DifferentFKID_WithoutTakeOverFails(t *testing.T) {
	existingFKID := uuid.Must(uuid.NewV4())
	newFKID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, mockAccount, mockSync, mockFK, mockKeys := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID, Name: "Apple Card"}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{AccountID: accID, SyncType: syncstore.SyncType_FinanceKit}, nil)
	mockFK.On("FindAccountLink", mock.Anything, newFKID).Return(nil, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{FinanceKitAccountID: existingFKID, AccountID: accID, APIKeyID: ownerKeyID, InstitutionName: "Apple"},
	}, nil)
	mockKeys.On("FindByID", mock.Anything, ownerKeyID).Return(&apikeystore.APIKey{ID: ownerKeyID, Name: "Phone A"}, nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: newFKID,
		APIKeyID:            callerKeyID,
		ExistingAccountID:   accID,
		TakeOver:            false,
	}

	err := action.Perform(context.Background(), w)
	require.Error(t, err)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Phone A", ownedErr.OwnerKeyName)
	mockFK.AssertNotCalled(t, "CreateAccountLink")
}

func TestFinanceKitLinkAccount_ExistingAccount_ManualOrPlaidRejected(t *testing.T) {
	for _, tc := range []struct {
		name    string
		syncRow *syncstore.Sync
	}{
		{name: "manual", syncRow: nil},
		{name: "plaid", syncRow: &syncstore.Sync{SyncType: syncstore.SyncType_Plaid}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accID := uuid.Must(uuid.NewV4())
			w, mockAccount, mockSync, _, _ := newFKLinkTestWriter(t)
			mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID}, nil)
			mockSync.On("FindByAccountID", mock.Anything, accID).Return(tc.syncRow, nil)

			action := &FinanceKitLinkAccount{
				FinanceKitAccountID: uuid.Must(uuid.NewV4()),
				APIKeyID:            uuid.Must(uuid.NewV4()),
				ExistingAccountID:   accID,
			}

			err := action.Perform(context.Background(), w)
			assert.ErrorIs(t, err, ErrNotFinanceKitAccount)
		})
	}
}

func TestFinanceKitLinkAccount_ExistingAccount_NotFound(t *testing.T) {
	accID := uuid.Must(uuid.NewV4())
	w, mockAccount, _, _, _ := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(nil, sql.ErrNoRows)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: uuid.Must(uuid.NewV4()),
		APIKeyID:            uuid.Must(uuid.NewV4()),
		ExistingAccountID:   accID,
	}

	err := action.Perform(context.Background(), w)
	assert.ErrorIs(t, err, ErrAccountNotFound)
}

func TestFinanceKitLinkAccount_ExistingAccount_TakeOverSetsSyncCutoffDateWhenSynced(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	oldFKID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	oldKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())
	lastSynced := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	expectedCutoff := lastSynced.Add(-14 * 24 * time.Hour)

	w, mockAccount, mockSync, mockFK, mockAPIKeys := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{
		AccountID:    accID,
		SyncType:     syncstore.SyncType_FinanceKit,
		LastSyncedAt: &lastSynced,
	}, nil)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(nil, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{
			FinanceKitAccountID: oldFKID,
			AccountID:           accID,
			APIKeyID:            oldKeyID,
			InstitutionName:     "Apple",
		},
	}, nil)
	mockAPIKeys.On("FindByID", mock.Anything, oldKeyID).Return(&apikeystore.APIKey{ID: oldKeyID, Name: "Phone A"}, nil)
	mockFK.On("DeactivateAccountLinks", mock.Anything, accID).Return(nil)
	mockFK.On("CreateAccountLink", mock.Anything, mock.MatchedBy(func(l *fkstore.AccountLink) bool {
		return l.FinanceKitAccountID == fkID &&
			l.AccountID == accID &&
			l.APIKeyID == keyID &&
			!l.Inactive &&
			l.SyncCutoffDate != nil &&
			l.SyncCutoffDate.Equal(expectedCutoff)
	})).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            keyID,
		ExistingAccountID:   accID,
		TakeOver:            true,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_ExistingAccount_TakeOverKeepsNilCutoffWhenNeverSynced(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	oldFKID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	oldKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, mockAccount, mockSync, mockFK, mockAPIKeys := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{
		AccountID:    accID,
		SyncType:     syncstore.SyncType_FinanceKit,
		LastSyncedAt: nil,
	}, nil)
	mockFK.On("FindAccountLink", mock.Anything, fkID).Return(nil, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{
			FinanceKitAccountID: oldFKID,
			AccountID:           accID,
			APIKeyID:            oldKeyID,
			InstitutionName:     "Apple",
		},
	}, nil)
	mockAPIKeys.On("FindByID", mock.Anything, oldKeyID).Return(&apikeystore.APIKey{ID: oldKeyID, Name: "Phone A"}, nil)
	mockFK.On("DeactivateAccountLinks", mock.Anything, accID).Return(nil)
	mockFK.On("CreateAccountLink", mock.Anything, mock.MatchedBy(func(l *fkstore.AccountLink) bool {
		return l.FinanceKitAccountID == fkID &&
			l.AccountID == accID &&
			l.APIKeyID == keyID &&
			!l.Inactive &&
			l.NeedsReconcile &&
			l.PendingInitialSync &&
			l.SyncCutoffDate == nil
	})).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: fkID,
		APIKeyID:            keyID,
		ExistingAccountID:   accID,
		TakeOver:            true,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_PingPongReTakeOverUpdatesCutoffAndResetsToken(t *testing.T) {
	phoneAFKID := uuid.Must(uuid.NewV4())
	phoneBFKID := uuid.Must(uuid.NewV4())
	keyA := uuid.Must(uuid.NewV4())
	keyB := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())
	lastSynced := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	expectedCutoff := lastSynced.Add(-14 * 24 * time.Hour)

	w, mockAccount, mockSync, mockFK, mockAPIKeys := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{
		AccountID:    accID,
		SyncType:     syncstore.SyncType_FinanceKit,
		LastSyncedAt: &lastSynced,
	}, nil)
	mockFK.On("FindAccountLink", mock.Anything, phoneAFKID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: phoneAFKID,
		AccountID:           accID,
		APIKeyID:            keyA,
		InstitutionName:     "Apple",
		TransactionToken:    []byte("stale-token-a"),
		SyncCutoffDate:      nil,
		Inactive:            true,
	}, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{
			FinanceKitAccountID: phoneAFKID,
			AccountID:           accID,
			APIKeyID:            keyA,
			InstitutionName:     "Apple",
			Inactive:            true,
		},
		{
			FinanceKitAccountID: phoneBFKID,
			AccountID:           accID,
			APIKeyID:            keyB,
			InstitutionName:     "Apple",
			Inactive:            false,
		},
	}, nil)
	mockAPIKeys.On("FindByID", mock.Anything, keyB).Return(&apikeystore.APIKey{ID: keyB, Name: "Phone B"}, nil)
	mockFK.On("DeactivateAccountLinks", mock.Anything, accID).Return(nil)
	mockFK.On("ReactivateAccountLink", mock.Anything, phoneAFKID, keyA, mock.MatchedBy(func(cutoff *time.Time) bool {
		return cutoff != nil && cutoff.Equal(expectedCutoff)
	}), true).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: phoneAFKID,
		APIKeyID:            keyA,
		ExistingAccountID:   accID,
		TakeOver:            true,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_SameKeyBackupRestoreDeactivatesOldDeviceLink(t *testing.T) {
	oldPhoneFKID := uuid.Must(uuid.NewV4())
	newPhoneFKID := uuid.Must(uuid.NewV4())
	restoredKeyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())
	lastSynced := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	expectedCutoff := lastSynced.Add(-14 * 24 * time.Hour)

	w, mockAccount, mockSync, mockFK, mockAPIKeys := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{ID: accID, SubType: "apple_card"}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{
		AccountID:    accID,
		SyncType:     syncstore.SyncType_FinanceKit,
		LastSyncedAt: &lastSynced,
	}, nil)
	mockFK.On("FindAccountLink", mock.Anything, newPhoneFKID).Return(nil, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{
		{
			FinanceKitAccountID: oldPhoneFKID,
			AccountID:           accID,
			APIKeyID:            restoredKeyID,
			InstitutionName:     "Apple",
			Inactive:            false,
		},
	}, nil)
	mockFK.On("DeactivateAccountLinks", mock.Anything, accID).Return(nil)
	mockFK.On("CreateAccountLink", mock.Anything, mock.MatchedBy(func(l *fkstore.AccountLink) bool {
		return l.FinanceKitAccountID == newPhoneFKID &&
			l.AccountID == accID &&
			l.APIKeyID == restoredKeyID &&
			!l.Inactive &&
			l.SyncCutoffDate != nil &&
			l.SyncCutoffDate.Equal(expectedCutoff)
	})).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: newPhoneFKID,
		APIKeyID:            restoredKeyID,
		ExistingAccountID:   accID,
		TakeOver:            false,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, accID, action.AccountID)
	mockAPIKeys.AssertNotCalled(t, "FindByID")
	mockFK.AssertExpectations(t)
}

func TestFinanceKitLinkAccount_ExistingAccount_AfterUnlinkRestoresAppleInstitutionName(t *testing.T) {
	newFKID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())

	w, mockAccount, mockSync, mockFK, _ := newFKLinkTestWriter(t)
	mockAccount.On("FindByIDForUpdate", mock.Anything, accID).Return(&account.Account{
		ID:      accID,
		Name:    "Apple Card",
		SubType: "apple_card",
	}, nil)
	mockSync.On("FindByAccountID", mock.Anything, accID).Return(&syncstore.Sync{
		AccountID: accID,
		SyncType:  syncstore.SyncType_FinanceKit,
	}, nil)
	mockFK.On("FindAccountLink", mock.Anything, newFKID).Return(nil, nil)
	mockFK.On("ListAccountLinksByAccountID", mock.Anything, accID).Return([]*fkstore.AccountLink{}, nil)
	mockFK.On("CreateAccountLink", mock.Anything, mock.MatchedBy(func(l *fkstore.AccountLink) bool {
		return l.FinanceKitAccountID == newFKID && l.InstitutionName == "Apple"
	})).Return(nil)

	action := &FinanceKitLinkAccount{
		FinanceKitAccountID: newFKID,
		APIKeyID:            keyID,
		ExistingAccountID:   accID,
	}

	require.NoError(t, action.Perform(context.Background(), w))
	mockFK.AssertNotCalled(t, "DeactivateAccountLinks")
	mockFK.AssertExpectations(t)
}
