package actions

import (
	"context"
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
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

func TestFinanceKitSync_UnlinkedAccount(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	w.FinanceKit.(*storage.MockIFinanceKitWriter).EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(nil, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            uuid.Must(uuid.NewV4()),
	}
	err := action.Perform(context.Background(), w)
	require.ErrorIs(t, err, ErrFinanceKitLinkNotFound)
}

func TestFinanceKitSync_OwnedByAnotherKey(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())

	w.FinanceKit.(*storage.MockIFinanceKitWriter).EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            ownerKeyID,
		}, nil)
	w.APIKeys.(*storage.MockIAPIKeyWriter).EXPECT().
		FindByID(mock.Anything, ownerKeyID).
		Return(&apikeystore.APIKey{ID: ownerKeyID, Name: "Other Phone"}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            callerKeyID,
	}
	err := action.Perform(context.Background(), w)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Other Phone", ownedErr.OwnerKeyName)
}

func TestFinanceKitSync_InactiveDeviceLinkSameKeyRejected(t *testing.T) {
	w := storage.NewWriterForTest()
	oldDeviceFKID := uuid.Must(uuid.NewV4())
	newDeviceFKID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	sharedKeyID := uuid.Must(uuid.NewV4())

	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, oldDeviceFKID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: oldDeviceFKID,
			AccountID:           accountID,
			APIKeyID:            sharedKeyID,
			Inactive:            true,
		}, nil)
	fkMock.EXPECT().
		ListAccountLinksByAccountID(mock.Anything, accountID).
		Return([]*fkstore.AccountLink{
			{FinanceKitAccountID: oldDeviceFKID, AccountID: accountID, APIKeyID: sharedKeyID, Inactive: true},
			{FinanceKitAccountID: newDeviceFKID, AccountID: accountID, APIKeyID: sharedKeyID, Inactive: false},
		}, nil)
	w.APIKeys.(*storage.MockIAPIKeyWriter).EXPECT().
		FindByID(mock.Anything, sharedKeyID).
		Return(&apikeystore.APIKey{ID: sharedKeyID, Name: "Restored iPhone"}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: oldDeviceFKID,
		APIKeyID:            sharedKeyID,
	}
	err := action.Perform(context.Background(), w)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Restored iPhone", ownedErr.OwnerKeyName)
}

func TestFinanceKitSync_StaleSyncVersion(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	expectedVersion := int64(2)

	w.FinanceKit.(*storage.MockIFinanceKitWriter).EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         3,
		}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		ExpectedSyncVersion: &expectedVersion,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: uuid.Must(uuid.NewV4()),
				Amount:                  decimal.RequireFromString("12.34"),
				Description:             "Coffee",
				TransactionDate:         time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
			},
		},
	}
	err := action.Perform(context.Background(), w)
	require.ErrorIs(t, err, ErrFinanceKitSyncVersionConflict)
	assert.Equal(t, int32(0), action.Inserted)
	assert.Equal(t, int32(0), action.Unchanged)
}

func TestFinanceKitSync_MixedBatchSignAndNameFallback(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	expectedVersion := int64(4)
	nextToken := []byte("tok-next")

	debitFKID := uuid.Must(uuid.NewV4())
	creditFKID := uuid.Must(uuid.NewV4())
	existingFKID := uuid.Must(uuid.NewV4())
	rejectedFKID := uuid.Must(uuid.NewV4())

	debitTxID := uuid.Must(uuid.NewV4())
	creditTxID := uuid.Must(uuid.NewV4())
	existingTxID := uuid.Must(uuid.NewV4())

	merchantName := "Blue Bottle"
	mcc := int32(5814)
	txDate1 := time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)
	txDate2 := time.Date(2026, 3, 2, 14, 0, 0, 0, time.UTC)

	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         4,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{debitFKID, creditFKID, existingFKID, rejectedFKID}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{
			existingFKID: {
				FinanceKitTransactionID: existingFKID,
				TransactionID:           existingTxID,
				AccountID:               accountID,
			},
		}, nil)
	txMock.EXPECT().
		FindByID(mock.Anything, existingTxID).
		Return(&transaction.Transaction{
			ID:              existingTxID,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-10.00"),
			TransactionName: "ALREADY LINKED",
			TransactionDate: txDate1,
			Pending:         false,
		}, nil).
		Once()

	txMock.EXPECT().
		Insert(mock.Anything, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
			return c.AccountID == accountID &&
				c.CategoryID == nil &&
				c.Amount.Equal(decimal.RequireFromString("-6.50")) &&
				c.TransactionName == "Blue Bottle" &&
				c.MerchantName != nil && *c.MerchantName == "Blue Bottle" &&
				c.TransactionDate.Equal(txDate1) &&
				c.NeedsReview
		})).
		Return(debitTxID, nil).
		Once()
	fkMock.EXPECT().
		CreateTransactionLink(mock.Anything, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == debitFKID &&
				l.TransactionID == debitTxID &&
				l.AccountID == accountID &&
				l.MerchantCategoryCode != nil && *l.MerchantCategoryCode == mcc
		})).
		Return(nil).
		Once()

	txMock.EXPECT().
		Insert(mock.Anything, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
			return c.AccountID == accountID &&
				c.CategoryID == nil &&
				c.Amount.Equal(decimal.RequireFromString("25.00")) &&
				c.TransactionName == "APPLE CASH DEPOSIT" &&
				c.MerchantName == nil &&
				c.TransactionDate.Equal(txDate2) &&
				c.NeedsReview
		})).
		Return(creditTxID, nil).
		Once()
	fkMock.EXPECT().
		CreateTransactionLink(mock.Anything, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == creditFKID &&
				l.TransactionID == creditTxID &&
				l.AccountID == accountID &&
				l.MerchantCategoryCode == nil
		})).
		Return(nil).
		Once()

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, nextToken, false, false).
		Return(int64(5), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID:  fkAccountID,
		APIKeyID:             keyID,
		ExpectedSyncVersion:  &expectedVersion,
		NextTransactionToken: nextToken,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: debitFKID,
				Amount:                  decimal.RequireFromString("6.50"),
				IsCredit:                false,
				Description:             "BLUE BOTTLE COFFEE",
				MerchantName:            &merchantName,
				MerchantCategoryCode:    &mcc,
				TransactionDate:         txDate1,
			},
			{
				FinanceKitTransactionID: creditFKID,
				Amount:                  decimal.RequireFromString("25.00"),
				IsCredit:                true,
				Description:             "APPLE CASH DEPOSIT",
				TransactionDate:         txDate2,
			},
			{
				FinanceKitTransactionID: existingFKID,
				Amount:                  decimal.RequireFromString("10.00"),
				IsCredit:                false,
				Description:             "ALREADY LINKED",
				TransactionDate:         txDate1,
			},
			{
				FinanceKitTransactionID: rejectedFKID,
				Amount:                  decimal.RequireFromString("99.00"),
				IsCredit:                false,
				Description:             "REJECTED",
				TransactionDate:         txDate1,
				Rejected:                true,
			},
		},
	}

	err := action.Perform(context.Background(), w)
	require.NoError(t, err)
	assert.Equal(t, int32(2), action.Inserted)
	assert.Equal(t, int32(1), action.Unchanged)
	assert.Equal(t, int64(5), action.SyncVersion)
}

func TestFinanceKitSync_RepeatedBatchAllUnchanged(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	txID := uuid.Must(uuid.NewV4())
	txDate := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)
	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{fkTxnID}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{
			fkTxnID: {
				FinanceKitTransactionID: fkTxnID,
				TransactionID:           txID,
				AccountID:               accountID,
			},
		}, nil)
	txMock.EXPECT().
		FindByID(mock.Anything, txID).
		Return(&transaction.Transaction{
			ID:              txID,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-10.00"),
			TransactionName: "COFFEE",
			TransactionDate: txDate,
			Pending:         false,
		}, nil).
		Once()
	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: fkTxnID,
				Amount:                  decimal.RequireFromString("10.00"),
				IsCredit:                false,
				Description:             "COFFEE",
				TransactionDate:         txDate,
			},
		},
	}

	err := action.Perform(context.Background(), w)
	require.NoError(t, err)
	assert.Equal(t, int32(0), action.Inserted)
	assert.Equal(t, int32(0), action.Updated)
	assert.Equal(t, int32(0), action.Deleted)
	assert.Equal(t, int32(1), action.Unchanged)
	assert.Equal(t, int64(2), action.SyncVersion)
}

func TestFinanceKitSync_UpdatesPendingToBookedAndDeletesRejectedAndUnknown(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())

	insertPendingFKID := uuid.Must(uuid.NewV4())
	insertPendingTxID := uuid.Must(uuid.NewV4())
	settleFKID := uuid.Must(uuid.NewV4())
	settleTxID := uuid.Must(uuid.NewV4())
	rejectedExistingFKID := uuid.Must(uuid.NewV4())
	rejectedExistingTxID := uuid.Must(uuid.NewV4())
	rejectedNewFKID := uuid.Must(uuid.NewV4())
	deletedExistingFKID := uuid.Must(uuid.NewV4())
	deletedExistingTxID := uuid.Must(uuid.NewV4())
	deletedUnknownFKID := uuid.Must(uuid.NewV4())

	catID := uuid.Must(uuid.NewV4())
	txDate := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)

	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         7,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{
			insertPendingFKID,
			settleFKID,
			rejectedExistingFKID,
			rejectedNewFKID,
			deletedExistingFKID,
			deletedUnknownFKID,
		}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{
			settleFKID: {
				FinanceKitTransactionID: settleFKID,
				TransactionID:           settleTxID,
				AccountID:               accountID,
			},
			rejectedExistingFKID: {
				FinanceKitTransactionID: rejectedExistingFKID,
				TransactionID:           rejectedExistingTxID,
				AccountID:               accountID,
			},
			deletedExistingFKID: {
				FinanceKitTransactionID: deletedExistingFKID,
				TransactionID:           deletedExistingTxID,
				AccountID:               accountID,
			},
		}, nil)

	txMock.EXPECT().
		Insert(mock.Anything, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
			return c.AccountID == accountID &&
				c.Amount.Equal(decimal.RequireFromString("-12.00")) &&
				c.Pending &&
				c.NeedsReview
		})).
		Return(insertPendingTxID, nil).
		Once()
	fkMock.EXPECT().
		CreateTransactionLink(mock.Anything, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == insertPendingFKID && l.TransactionID == insertPendingTxID
		})).
		Return(nil).
		Once()

	txMock.EXPECT().
		FindByID(mock.Anything, settleTxID).
		Return(&transaction.Transaction{
			ID:              settleTxID,
			AccountID:       accountID,
			CategoryID:      &catID,
			Amount:          decimal.RequireFromString("-20.00"),
			TransactionName: "RESTAURANT",
			TransactionDate: txDate,
			NeedsReview:     false,
			Pending:         true,
		}, nil).
		Once()
	txMock.EXPECT().
		Update(mock.Anything, settleTxID, &transaction.TransactionUpdate{
			Amount:          decimal.RequireFromString("-24.00"),
			TransactionName: "RESTAURANT",
			MerchantName:    nil,
			TransactionDate: txDate,
			Pending:         false,
		}).
		Return(nil).
		Once()
	fkMock.EXPECT().
		UpdateTransactionLink(mock.Anything, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == settleFKID &&
				l.WalletAmount != nil &&
				l.WalletAmount.Equal(decimal.RequireFromString("-24.00"))
		})).
		Return(nil).
		Once()

	txMock.EXPECT().Delete(mock.Anything, rejectedExistingTxID).Return(&transaction.Transaction{ID: rejectedExistingTxID}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, rejectedExistingFKID).Return(nil).Once()

	txMock.EXPECT().Delete(mock.Anything, deletedExistingTxID).Return(&transaction.Transaction{ID: deletedExistingTxID}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, deletedExistingFKID).Return(nil).Once()

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(8), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: insertPendingFKID,
				Amount:                  decimal.RequireFromString("12.00"),
				IsCredit:                false,
				Description:             "PENDING HOLD",
				TransactionDate:         txDate,
				Pending:                 true,
			},
			{
				FinanceKitTransactionID: settleFKID,
				Amount:                  decimal.RequireFromString("24.00"),
				IsCredit:                false,
				Description:             "RESTAURANT",
				TransactionDate:         txDate,
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: rejectedExistingFKID,
				Amount:                  decimal.RequireFromString("15.00"),
				IsCredit:                false,
				Description:             "REJECTED AFTER INSERT",
				TransactionDate:         txDate,
				Rejected:                true,
			},
			{
				FinanceKitTransactionID: rejectedNewFKID,
				Amount:                  decimal.RequireFromString("99.00"),
				IsCredit:                false,
				Description:             "REJECTED FIRST SIGHT",
				TransactionDate:         txDate,
				Rejected:                true,
			},
		},
		DeletedTransactionIDs: []uuid.UUID{deletedExistingFKID, deletedUnknownFKID},
	}

	err := action.Perform(context.Background(), w)
	require.NoError(t, err)
	assert.Equal(t, int32(1), action.Inserted)
	assert.Equal(t, int32(1), action.Updated)
	assert.Equal(t, int32(2), action.Deleted)
	assert.Equal(t, int32(0), action.Unchanged)
	assert.Equal(t, int64(8), action.SyncVersion)
}

func TestFinanceKitSync_SnapshotOnlyUpdatesLastSyncedAt(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	asOf := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	limit := decimal.RequireFromString("10000.00")

	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	accMock := w.Account.(*storage.MockIAccountWriter)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         3,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	accMock.EXPECT().
		FindByIDForUpdate(mock.Anything, accountID).
		Return(&account.Account{ID: accountID, Type: account.AccountTypeCreditCards}, nil).
		Once()
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		FindByAccountID(mock.Anything, accountID).
		Return(&syncstore.Sync{AccountID: accountID}, nil).
		Once()
	accMock.EXPECT().
		Update(mock.Anything, accountID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
			return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString("321.45")) &&
				u.CreditLimit != nil && u.CreditLimit.Equal(limit)
		})).
		Return(nil).
		Once()
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		SetBalanceAsOf(mock.Anything, accountID, asOf).
		Return(nil).
		Once()
	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(4), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		BalanceSnapshot: &FinanceKitBalanceSnapshot{
			Booked: &FinanceKitBalanceEntry{
				Amount:   decimal.RequireFromString("321.45"),
				IsCredit: false,
				AsOf:     asOf,
			},
		},
		CreditLimit: &limit,
	}

	err := action.Perform(context.Background(), w)
	require.NoError(t, err)
	assert.Equal(t, int64(4), action.SyncVersion)
}

func TestFinanceKitSync_ReconcileRemovesStrayAndClearsNeedsReconcile(t *testing.T) {
	cases := []struct {
		name       string
		presentIDs []uuid.UUID
		wantDel    int32
	}{
		{
			name:       "removes stray row and keeps surviving row",
			presentIDs: []uuid.UUID{uuid.Must(uuid.NewV4())},
			wantDel:    1,
		},
		{
			name:       "empty present_transaction_ids removes all linked rows",
			presentIDs: []uuid.UUID{},
			wantDel:    2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := storage.NewWriterForTest()
			fkAccountID := uuid.Must(uuid.NewV4())
			accountID := uuid.Must(uuid.NewV4())
			keyID := uuid.Must(uuid.NewV4())

			keepFKID := uuid.Must(uuid.NewV4())
			if len(tc.presentIDs) > 0 {
				keepFKID = tc.presentIDs[0]
			}
			keepTxID := uuid.Must(uuid.NewV4())
			strayFKID := uuid.Must(uuid.NewV4())
			strayTxID := uuid.Must(uuid.NewV4())

			fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
			txMock := w.Transaction.(*storage.MockITransactionWriter)

			fkMock.EXPECT().
				FindAccountLinkForUpdate(mock.Anything, fkAccountID).
				Return(&fkstore.AccountLink{
					FinanceKitAccountID: fkAccountID,
					AccountID:           accountID,
					APIKeyID:            keyID,
					SyncVersion:         9,
					NeedsReconcile:      true,
				}, nil)
			fkMock.EXPECT().
				FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{}).
				Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
			fkMock.EXPECT().
				ListTransactionLinksByAccountID(mock.Anything, accountID).
				Return([]*fkstore.TransactionLink{
					{FinanceKitTransactionID: keepFKID, TransactionID: keepTxID, AccountID: accountID},
					{FinanceKitTransactionID: strayFKID, TransactionID: strayTxID, AccountID: accountID},
				}, nil).
				Once()

			txMock.EXPECT().Delete(mock.Anything, strayTxID).Return(&transaction.Transaction{ID: strayTxID}, nil).Once()
			fkMock.EXPECT().DeleteTransactionLink(mock.Anything, strayFKID).Return(nil).Once()
			if len(tc.presentIDs) == 0 {
				txMock.EXPECT().Delete(mock.Anything, keepTxID).Return(&transaction.Transaction{ID: keepTxID}, nil).Once()
				fkMock.EXPECT().DeleteTransactionLink(mock.Anything, keepFKID).Return(nil).Once()
			}

			fkMock.EXPECT().
				AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), true, false).
				Return(int64(10), nil)
			w.Sync.(*storage.MockISyncWriter).EXPECT().
				TouchLastSyncedAt(mock.Anything, accountID).
				Return(nil).
				Once()

			action := &FinanceKitSync{
				FinanceKitAccountID:   fkAccountID,
				APIKeyID:              keyID,
				Reconcile:             true,
				PresentTransactionIDs: tc.presentIDs,
			}

			err := action.Perform(context.Background(), w)
			require.NoError(t, err)
			assert.Equal(t, tc.wantDel, action.Deleted)
			assert.Equal(t, int64(10), action.SyncVersion)
		})
	}
}

func TestFinanceKitSync_CutoffSkipsPreCutoverBookedAndKeepsPending(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	oldBookedID := uuid.Must(uuid.NewV4())
	oldPendingID := uuid.Must(uuid.NewV4())
	newPendingTxID := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{oldBookedID, oldPendingID}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListUnclaimedPendingTransactionLinks(mock.Anything, accountID, fkAccountID).
		Return([]*fkstore.UnclaimedPendingLink{}, nil).
		Once()
	fkMock.EXPECT().
		FindUnclaimedTransactionLink(
			mock.Anything,
			accountID,
			fkAccountID,
			decimal.RequireFromString("-8.50"),
			time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC),
			"Pending Cafe",
		).
		Return(nil, nil).
		Once()
	txMock.EXPECT().
		Insert(mock.Anything, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
			return c.AccountID == accountID && c.Pending && c.TransactionName == "Pending Cafe"
		})).
		Return(newPendingTxID, nil).
		Once()
	fkMock.EXPECT().
		CreateTransactionLink(mock.Anything, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == oldPendingID &&
				l.TransactionID == newPendingTxID &&
				l.FinanceKitAccountID != nil &&
				*l.FinanceKitAccountID == fkAccountID
		})).
		Return(nil).
		Once()
	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: oldBookedID,
				Amount:                  decimal.RequireFromString("50.00"),
				Description:             "Old Grocery",
				TransactionDate:         time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: oldPendingID,
				Amount:                  decimal.RequireFromString("8.50"),
				Description:             "Pending Cafe",
				TransactionDate:         time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC),
				Pending:                 true,
			},
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(1), action.Inserted)
	assert.Equal(t, int32(1), action.Unchanged)
}

func TestFinanceKitSync_CutoffOverlapRekeyAndPendingToBooked(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	oldFKID := uuid.Must(uuid.NewV4())
	newFKID := uuid.Must(uuid.NewV4())
	existingTxID := uuid.Must(uuid.NewV4())
	catID := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	txDate := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{newFKID}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListUnclaimedPendingTransactionLinks(mock.Anything, accountID, fkAccountID).
		Return([]*fkstore.UnclaimedPendingLink{}, nil).
		Once()
	fkMock.EXPECT().
		FindUnclaimedTransactionLink(
			mock.Anything,
			accountID,
			fkAccountID,
			decimal.RequireFromString("-12.00"),
			txDate,
			"Coffee Shop",
		).
		Return(&fkstore.TransactionLink{
			FinanceKitTransactionID: oldFKID,
			TransactionID:           existingTxID,
			AccountID:               accountID,
		}, nil).
		Once()
	fkMock.EXPECT().
		RekeyTransactionLink(mock.Anything, oldFKID, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == newFKID &&
				l.FinanceKitAccountID != nil &&
				*l.FinanceKitAccountID == fkAccountID &&
				l.MerchantCategoryCode == nil
		})).
		Return(nil).
		Once()
	txMock.EXPECT().
		FindByID(mock.Anything, existingTxID).
		Return(&transaction.Transaction{
			ID:              existingTxID,
			AccountID:       accountID,
			CategoryID:      &catID,
			Amount:          decimal.RequireFromString("-12.00"),
			TransactionName: "Coffee Shop",
			TransactionDate: txDate,
			NeedsReview:     false,
			Pending:         true,
		}, nil).
		Once()
	txMock.EXPECT().
		Update(mock.Anything, existingTxID, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
			return !u.Pending && u.Amount.Equal(decimal.RequireFromString("-12.00"))
		})).
		Return(nil).
		Once()
	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: newFKID,
				Amount:                  decimal.RequireFromString("12.00"),
				Description:             "Coffee Shop",
				TransactionDate:         txDate,
				Pending:                 false,
			},
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(1), action.Updated)
	assert.Equal(t, int32(0), action.Inserted)
	txMock.AssertNotCalled(t, "Insert")
}

func TestFinanceKitSync_CutoffTwoIdenticalChargesStayTwo(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	oldFK1 := uuid.Must(uuid.NewV4())
	oldFK2 := uuid.Must(uuid.NewV4())
	newFK1 := uuid.Must(uuid.NewV4())
	newFK2 := uuid.Must(uuid.NewV4())
	tx1 := uuid.Must(uuid.NewV4())
	tx2 := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	txDate := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{newFK1, newFK2}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListUnclaimedPendingTransactionLinks(mock.Anything, accountID, fkAccountID).
		Return([]*fkstore.UnclaimedPendingLink{}, nil).
		Once()

	fkMock.EXPECT().
		FindUnclaimedTransactionLink(mock.Anything, accountID, fkAccountID, decimal.RequireFromString("-5.00"), txDate, "Coffee").
		Return(&fkstore.TransactionLink{FinanceKitTransactionID: oldFK1, TransactionID: tx1, AccountID: accountID}, nil).
		Once()
	fkMock.EXPECT().
		RekeyTransactionLink(mock.Anything, oldFK1, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == newFK1 && l.FinanceKitAccountID != nil && *l.FinanceKitAccountID == fkAccountID
		})).
		Return(nil).
		Once()
	txMock.EXPECT().
		FindByID(mock.Anything, tx1).
		Return(&transaction.Transaction{
			ID:              tx1,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-5.00"),
			TransactionName: "Coffee",
			TransactionDate: txDate,
		}, nil).
		Once()

	fkMock.EXPECT().
		FindUnclaimedTransactionLink(mock.Anything, accountID, fkAccountID, decimal.RequireFromString("-5.00"), txDate, "Coffee").
		Return(&fkstore.TransactionLink{FinanceKitTransactionID: oldFK2, TransactionID: tx2, AccountID: accountID}, nil).
		Once()
	fkMock.EXPECT().
		RekeyTransactionLink(mock.Anything, oldFK2, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == newFK2 && l.FinanceKitAccountID != nil && *l.FinanceKitAccountID == fkAccountID
		})).
		Return(nil).
		Once()
	txMock.EXPECT().
		FindByID(mock.Anything, tx2).
		Return(&transaction.Transaction{
			ID:              tx2,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-5.00"),
			TransactionName: "Coffee",
			TransactionDate: txDate,
		}, nil).
		Once()

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: newFK1,
				Amount:                  decimal.RequireFromString("5.00"),
				Description:             "Coffee",
				TransactionDate:         txDate,
			},
			{
				FinanceKitTransactionID: newFK2,
				Amount:                  decimal.RequireFromString("5.00"),
				Description:             "Coffee",
				TransactionDate:         txDate,
			},
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(2), action.Unchanged)
	assert.Equal(t, int32(0), action.Inserted)
	fkMock.AssertExpectations(t)
}

func TestFinanceKitSync_CutoffScopedReconcilePreservesPreCutover(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	preCutoverOrphanFK := uuid.Must(uuid.NewV4())
	preCutoverOrphanTx := uuid.Must(uuid.NewV4())
	postCutoverOrphanFK := uuid.Must(uuid.NewV4())
	postCutoverOrphanTx := uuid.Must(uuid.NewV4())
	keepFK := uuid.Must(uuid.NewV4())
	keepTx := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         3,
			NeedsReconcile:      true,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListTransactionLinksWithDatesByAccountID(mock.Anything, accountID).
		Return([]*fkstore.TransactionLinkWithDate{
			{
				FinanceKitTransactionID: preCutoverOrphanFK,
				TransactionID:           preCutoverOrphanTx,
				TransactionDate:         time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
			},
			{
				FinanceKitTransactionID: postCutoverOrphanFK,
				TransactionID:           postCutoverOrphanTx,
				TransactionDate:         time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
			},
			{
				FinanceKitTransactionID: keepFK,
				TransactionID:           keepTx,
				TransactionDate:         time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
			},
		}, nil).
		Once()

	txMock.EXPECT().Delete(mock.Anything, postCutoverOrphanTx).Return(&transaction.Transaction{ID: postCutoverOrphanTx}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, postCutoverOrphanFK).Return(nil).Once()
	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), true, false).
		Return(int64(4), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID:   fkAccountID,
		APIKeyID:              keyID,
		Reconcile:             true,
		PresentTransactionIDs: []uuid.UUID{keepFK},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(1), action.Deleted)
	txMock.AssertNotCalled(t, "Delete", mock.Anything, preCutoverOrphanTx)
	fkMock.AssertNotCalled(t, "DeleteTransactionLink", mock.Anything, preCutoverOrphanFK)
}

func TestFinanceKitSync_PendingInitialSyncDefersLastSyncedAtUntilTrailingBatch(t *testing.T) {
	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	txFKID := uuid.Must(uuid.NewV4())
	txID := uuid.Must(uuid.NewV4())
	txDate := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	asOf := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	w1 := storage.NewWriterForTest()
	fkMock1 := w1.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock1 := w1.Transaction.(*storage.MockITransactionWriter)
	syncMock1 := w1.Sync.(*storage.MockISyncWriter)

	fkMock1.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         0,
			PendingInitialSync:  true,
		}, nil)
	fkMock1.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{txFKID}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	txMock1.EXPECT().
		Insert(mock.Anything, mock.Anything).
		Return(txID, nil).
		Once()
	fkMock1.EXPECT().
		CreateTransactionLink(mock.Anything, mock.Anything).
		Return(nil).
		Once()
	fkMock1.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte("chunk-1"), false, false).
		Return(int64(1), nil)

	chunkAction := &FinanceKitSync{
		FinanceKitAccountID:  fkAccountID,
		APIKeyID:             keyID,
		NextTransactionToken: []byte("chunk-1"),
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: txFKID,
				Amount:                  decimal.RequireFromString("12.00"),
				Description:             "First Chunk Purchase",
				TransactionDate:         txDate,
			},
		},
	}
	require.NoError(t, chunkAction.Perform(context.Background(), w1))
	syncMock1.AssertNotCalled(t, "TouchLastSyncedAt", mock.Anything, mock.Anything)

	w2 := storage.NewWriterForTest()
	fkMock2 := w2.FinanceKit.(*storage.MockIFinanceKitWriter)
	accMock2 := w2.Account.(*storage.MockIAccountWriter)
	syncMock2 := w2.Sync.(*storage.MockISyncWriter)

	fkMock2.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			TransactionToken:    []byte("chunk-1"),
			SyncVersion:         1,
			PendingInitialSync:  true,
		}, nil)
	fkMock2.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	accMock2.EXPECT().
		FindByIDForUpdate(mock.Anything, accountID).
		Return(&account.Account{ID: accountID, Type: account.AccountTypeCash}, nil).
		Once()
	syncMock2.EXPECT().
		FindByAccountID(mock.Anything, accountID).
		Return(&syncstore.Sync{AccountID: accountID}, nil).
		Once()
	accMock2.EXPECT().
		Update(mock.Anything, accountID, mock.Anything).
		Return(nil).
		Once()
	syncMock2.EXPECT().
		SetBalanceAsOf(mock.Anything, accountID, asOf).
		Return(nil).
		Once()
	fkMock2.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, true).
		Return(int64(2), nil)
	syncMock2.EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	trailingAction := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		BalanceSnapshot: &FinanceKitBalanceSnapshot{
			Booked: &FinanceKitBalanceEntry{
				Amount:   decimal.RequireFromString("100.00"),
				IsCredit: true,
				AsOf:     asOf,
			},
		},
	}
	require.NoError(t, trailingAction.Perform(context.Background(), w2))
	assert.Equal(t, int64(2), trailingAction.SyncVersion)
}

func TestFinanceKitSync_CutoffOverlapRekeyWithTipMerchantEnrichmentAndMidnightShift(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())

	oldTipPendingFK := uuid.Must(uuid.NewV4())
	oldTipPendingTx := uuid.Must(uuid.NewV4())
	newBookedTipFK := uuid.Must(uuid.NewV4())

	oldExactPendingFK := uuid.Must(uuid.NewV4())
	oldExactPendingTx := uuid.Must(uuid.NewV4())
	newExactPendingFK := uuid.Must(uuid.NewV4())

	catID := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	authDate := time.Date(2026, 12, 4, 23, 50, 0, 0, time.UTC)
	settledDate := time.Date(2026, 12, 5, 0, 15, 0, 0, time.UTC)
	exactDate := time.Date(2026, 12, 5, 19, 0, 0, 0, time.UTC)
	rawDesc := "TST* BISTRO 42"
	enrichedMerchant := "Bistro 42"

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{newBookedTipFK, newExactPendingFK}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListUnclaimedPendingTransactionLinks(mock.Anything, accountID, fkAccountID).
		Return([]*fkstore.UnclaimedPendingLink{
			{
				TransactionLink: fkstore.TransactionLink{
					FinanceKitTransactionID: oldTipPendingFK,
					TransactionID:           oldTipPendingTx,
					AccountID:               accountID,
					WalletDescription:       &rawDesc,
				},
				Amount:          decimal.RequireFromString("-20.00"),
				TransactionName: rawDesc,
				TransactionDate: authDate,
			},
			{
				TransactionLink: fkstore.TransactionLink{
					FinanceKitTransactionID: oldExactPendingFK,
					TransactionID:           oldExactPendingTx,
					AccountID:               accountID,
					WalletDescription:       &rawDesc,
				},
				Amount:          decimal.RequireFromString("-50.00"),
				TransactionName: rawDesc,
				TransactionDate: exactDate,
			},
		}, nil).
		Once()

	fkMock.EXPECT().
		FindUnclaimedTransactionLink(mock.Anything, accountID, fkAccountID, decimal.RequireFromString("-24.00"), settledDate, enrichedMerchant).
		Return(nil, nil).
		Once()
	fkMock.EXPECT().
		FindUnclaimedTransactionLink(mock.Anything, accountID, fkAccountID, decimal.RequireFromString("-50.00"), exactDate, rawDesc).
		Return(&fkstore.TransactionLink{
			FinanceKitTransactionID: oldExactPendingFK,
			TransactionID:           oldExactPendingTx,
			AccountID:               accountID,
		}, nil).
		Once()
	fkMock.EXPECT().
		RekeyTransactionLink(mock.Anything, oldExactPendingFK, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == newExactPendingFK
		})).
		Return(nil).
		Once()
	txMock.EXPECT().
		FindByID(mock.Anything, oldExactPendingTx).
		Return(&transaction.Transaction{
			ID:              oldExactPendingTx,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-50.00"),
			TransactionName: rawDesc,
			TransactionDate: exactDate,
			Pending:         true,
		}, nil).
		Once()

	fkMock.EXPECT().
		RekeyTransactionLink(mock.Anything, oldTipPendingFK, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == newBookedTipFK &&
				l.WalletAmount != nil &&
				l.WalletAmount.Equal(decimal.RequireFromString("-24.00"))
		})).
		Return(nil).
		Once()
	txMock.EXPECT().
		FindByID(mock.Anything, oldTipPendingTx).
		Return(&transaction.Transaction{
			ID:              oldTipPendingTx,
			AccountID:       accountID,
			CategoryID:      &catID,
			Amount:          decimal.RequireFromString("-20.00"),
			TransactionName: rawDesc,
			TransactionDate: authDate,
			NeedsReview:     false,
			Pending:         true,
		}, nil).
		Once()
	txMock.EXPECT().
		Update(mock.Anything, oldTipPendingTx, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
			return !u.Pending &&
				u.Amount.Equal(decimal.RequireFromString("-24.00")) &&
				u.TransactionName == enrichedMerchant
		})).
		Return(nil).
		Once()

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: newBookedTipFK,
				Amount:                  decimal.RequireFromString("24.00"),
				Description:             "BISTRO 42",
				MerchantName:            &enrichedMerchant,
				TransactionDate:         settledDate,
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: newExactPendingFK,
				Amount:                  decimal.RequireFromString("50.00"),
				Description:             rawDesc,
				TransactionDate:         exactDate,
				Pending:                 true,
			},
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(0), action.Inserted)
	assert.Equal(t, int32(1), action.Updated)
	assert.Equal(t, int32(1), action.Unchanged)
	txMock.AssertNotCalled(t, "Insert")
}

func TestFinanceKitSync_CutoffPreCutoverPendingSettlesAndRejectedPendingDeletes(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())

	oldHotelPendingFK := uuid.Must(uuid.NewV4())
	oldHotelPendingTx := uuid.Must(uuid.NewV4())
	newHotelBookedFK := uuid.Must(uuid.NewV4())

	oldHoldPendingFK := uuid.Must(uuid.NewV4())
	oldHoldPendingTx := uuid.Must(uuid.NewV4())
	newHoldRejectedFK := uuid.Must(uuid.NewV4())

	cutoff := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	preCutoffDate := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	holdDate := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	hotelDesc := "GRAND HOTEL"
	holdDesc := "GAS STATION AUTH"

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{newHotelBookedFK, newHoldRejectedFK}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListUnclaimedPendingTransactionLinks(mock.Anything, accountID, fkAccountID).
		Return([]*fkstore.UnclaimedPendingLink{
			{
				TransactionLink: fkstore.TransactionLink{
					FinanceKitTransactionID: oldHotelPendingFK,
					TransactionID:           oldHotelPendingTx,
					AccountID:               accountID,
					WalletDescription:       &hotelDesc,
				},
				Amount:          decimal.RequireFromString("-300.00"),
				TransactionName: hotelDesc,
				TransactionDate: preCutoffDate,
			},
			{
				TransactionLink: fkstore.TransactionLink{
					FinanceKitTransactionID: oldHoldPendingFK,
					TransactionID:           oldHoldPendingTx,
					AccountID:               accountID,
					WalletDescription:       &holdDesc,
				},
				Amount:          decimal.RequireFromString("-100.00"),
				TransactionName: holdDesc,
				TransactionDate: holdDate,
			},
		}, nil).
		Once()

	fkMock.EXPECT().
		RekeyTransactionLink(mock.Anything, oldHotelPendingFK, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
			return l.FinanceKitTransactionID == newHotelBookedFK
		})).
		Return(nil).
		Once()
	txMock.EXPECT().
		FindByID(mock.Anything, oldHotelPendingTx).
		Return(&transaction.Transaction{
			ID:              oldHotelPendingTx,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-300.00"),
			TransactionName: hotelDesc,
			TransactionDate: preCutoffDate,
			Pending:         true,
		}, nil).
		Once()
	txMock.EXPECT().
		Update(mock.Anything, oldHotelPendingTx, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
			return !u.Pending && u.Amount.Equal(decimal.RequireFromString("-325.00"))
		})).
		Return(nil).
		Once()

	txMock.EXPECT().Delete(mock.Anything, oldHoldPendingTx).Return(&transaction.Transaction{ID: oldHoldPendingTx}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, oldHoldPendingFK).Return(nil).Once()

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: newHotelBookedFK,
				Amount:                  decimal.RequireFromString("325.00"),
				Description:             hotelDesc,
				TransactionDate:         preCutoffDate,
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: newHoldRejectedFK,
				Amount:                  decimal.RequireFromString("100.00"),
				Description:             holdDesc,
				TransactionDate:         holdDate,
				Rejected:                true,
			},
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(1), action.Updated)
	assert.Equal(t, int32(1), action.Deleted)
	assert.Equal(t, int32(0), action.Inserted)
}

func TestFinanceKitSync_CutoffPreservesWebUIManualEditsAndOrdersSameDayChronologically(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())

	oldMorningFK := uuid.Must(uuid.NewV4())
	morningTxID := uuid.Must(uuid.NewV4())
	newMorningFK := uuid.Must(uuid.NewV4())
	newEveningFK := uuid.Must(uuid.NewV4())
	eveningTxID := uuid.Must(uuid.NewV4())

	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	morningDate := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	eveningDate := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	walletAmt := decimal.RequireFromString("-5.00")
	walletName := "AMZN Mktp US"

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         1,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{newEveningFK, newMorningFK}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListUnclaimedPendingTransactionLinks(mock.Anything, accountID, fkAccountID).
		Return([]*fkstore.UnclaimedPendingLink{}, nil).
		Once()

	mock.InOrder(
		fkMock.EXPECT().
			FindUnclaimedTransactionLink(mock.Anything, accountID, fkAccountID, walletAmt, morningDate, walletName).
			Return(&fkstore.TransactionLink{
				FinanceKitTransactionID: oldMorningFK,
				TransactionID:           morningTxID,
				AccountID:               accountID,
				WalletAmount:            &walletAmt,
				WalletTransactionName:   &walletName,
				WalletTransactionDate:   &morningDate,
			}, nil).
			Once(),
		fkMock.EXPECT().
			RekeyTransactionLink(mock.Anything, oldMorningFK, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
				return l.FinanceKitTransactionID == newMorningFK
			})).
			Return(nil).
			Once(),
		txMock.EXPECT().
			FindByID(mock.Anything, morningTxID).
			Return(&transaction.Transaction{
				ID:              morningTxID,
				AccountID:       accountID,
				Amount:          walletAmt,
				TransactionName: "Birthday Gift (Renamed in Web UI)",
				TransactionDate: morningDate,
				Pending:         false,
			}, nil).
			Once(),
		fkMock.EXPECT().
			FindUnclaimedTransactionLink(mock.Anything, accountID, fkAccountID, walletAmt, eveningDate, walletName).
			Return(nil, nil).
			Once(),
		txMock.EXPECT().
			Insert(mock.Anything, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
				return c.TransactionDate.Equal(eveningDate) && c.TransactionName == walletName
			})).
			Return(eveningTxID, nil).
			Once(),
		fkMock.EXPECT().
			CreateTransactionLink(mock.Anything, mock.MatchedBy(func(l *fkstore.TransactionLink) bool {
				return l.FinanceKitTransactionID == newEveningFK && l.TransactionID == eveningTxID
			})).
			Return(nil).
			Once(),
	)

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false, false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	// Delivered newest-first (evening before morning), matching FinanceKit's reverse-chronological order.
	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: newEveningFK,
				Amount:                  decimal.RequireFromString("5.00"),
				Description:             walletName,
				TransactionDate:         eveningDate,
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: newMorningFK,
				Amount:                  decimal.RequireFromString("5.00"),
				Description:             walletName,
				TransactionDate:         morningDate,
				Pending:                 false,
			},
		},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(1), action.Inserted)
	assert.Equal(t, int32(1), action.Unchanged)
	assert.Equal(t, int32(0), action.Updated)
	txMock.AssertNotCalled(t, "Update", mock.Anything, morningTxID, mock.Anything)
}

func TestFinanceKitSync_CutoffScopedReconcileRemovesOrphanedPreCutoverPending(t *testing.T) {
	w := storage.NewWriterForTest()
	fkMock := w.FinanceKit.(*storage.MockIFinanceKitWriter)
	txMock := w.Transaction.(*storage.MockITransactionWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	preCutoffBookedFK := uuid.Must(uuid.NewV4())
	preCutoffBookedTx := uuid.Must(uuid.NewV4())
	preCutoffPendingFK := uuid.Must(uuid.NewV4())
	preCutoffPendingTx := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)

	fkMock.EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(&fkstore.AccountLink{
			FinanceKitAccountID: fkAccountID,
			AccountID:           accountID,
			APIKeyID:            keyID,
			SyncVersion:         3,
			NeedsReconcile:      true,
			SyncCutoffDate:      &cutoff,
		}, nil)
	fkMock.EXPECT().
		FindTransactionLinksByIDs(mock.Anything, []uuid.UUID{}).
		Return(map[uuid.UUID]*fkstore.TransactionLink{}, nil)
	fkMock.EXPECT().
		ListTransactionLinksWithDatesByAccountID(mock.Anything, accountID).
		Return([]*fkstore.TransactionLinkWithDate{
			{
				FinanceKitTransactionID: preCutoffBookedFK,
				TransactionID:           preCutoffBookedTx,
				TransactionDate:         time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: preCutoffPendingFK,
				TransactionID:           preCutoffPendingTx,
				TransactionDate:         time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC),
				Pending:                 true,
			},
		}, nil).
		Once()

	txMock.EXPECT().Delete(mock.Anything, preCutoffPendingTx).Return(&transaction.Transaction{ID: preCutoffPendingTx}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, preCutoffPendingFK).Return(nil).Once()
	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), true, false).
		Return(int64(4), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitSync{
		FinanceKitAccountID:   fkAccountID,
		APIKeyID:              keyID,
		Reconcile:             true,
		PresentTransactionIDs: []uuid.UUID{},
	}

	require.NoError(t, action.Perform(context.Background(), w))
	assert.Equal(t, int32(1), action.Deleted)
	txMock.AssertNotCalled(t, "Delete", mock.Anything, preCutoffBookedTx)
}
