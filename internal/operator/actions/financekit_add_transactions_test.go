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

func TestFinanceKitAddTransactions_UnlinkedAccount(t *testing.T) {
	w := storage.NewWriterForTest()
	fkAccountID := uuid.Must(uuid.NewV4())
	w.FinanceKit.(*storage.MockIFinanceKitWriter).EXPECT().
		FindAccountLinkForUpdate(mock.Anything, fkAccountID).
		Return(nil, nil)

	action := &FinanceKitAddTransactions{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            uuid.Must(uuid.NewV4()),
	}
	err := action.Perform(context.Background(), w)
	require.ErrorIs(t, err, ErrFinanceKitLinkNotFound)
}

func TestFinanceKitAddTransactions_OwnedByAnotherKey(t *testing.T) {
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

	action := &FinanceKitAddTransactions{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            callerKeyID,
	}
	err := action.Perform(context.Background(), w)
	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Other Phone", ownedErr.OwnerKeyName)
}

func TestFinanceKitAddTransactions_StaleSyncVersion(t *testing.T) {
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

	action := &FinanceKitAddTransactions{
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

func TestFinanceKitAddTransactions_MixedBatchSignAndNameFallback(t *testing.T) {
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
		AdvanceAccountSyncState(mock.Anything, fkAccountID, nextToken, false).
		Return(int64(5), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitAddTransactions{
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

func TestFinanceKitAddTransactions_RepeatedBatchAllUnchanged(t *testing.T) {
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
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false).
		Return(int64(2), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitAddTransactions{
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

func TestFinanceKitAddTransactions_UpdatesPendingToBookedAndDeletesRejectedAndUnknown(t *testing.T) {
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
	fkMock.EXPECT().TouchTransactionLink(mock.Anything, settleFKID).Return(nil).Once()

	txMock.EXPECT().Delete(mock.Anything, rejectedExistingTxID).Return(&transaction.Transaction{ID: rejectedExistingTxID}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, rejectedExistingFKID).Return(nil).Once()

	txMock.EXPECT().Delete(mock.Anything, deletedExistingTxID).Return(&transaction.Transaction{ID: deletedExistingTxID}, nil).Once()
	fkMock.EXPECT().DeleteTransactionLink(mock.Anything, deletedExistingFKID).Return(nil).Once()

	fkMock.EXPECT().
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false).
		Return(int64(8), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitAddTransactions{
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

func TestFinanceKitAddTransactions_SnapshotOnlyUpdatesLastSyncedAt(t *testing.T) {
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
		AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), false).
		Return(int64(4), nil)
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		TouchLastSyncedAt(mock.Anything, accountID).
		Return(nil).
		Once()

	action := &FinanceKitAddTransactions{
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

func TestFinanceKitAddTransactions_ReconcileRemovesStrayAndClearsNeedsReconcile(t *testing.T) {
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
				AdvanceAccountSyncState(mock.Anything, fkAccountID, []byte(nil), true).
				Return(int64(10), nil)
			w.Sync.(*storage.MockISyncWriter).EXPECT().
				TouchLastSyncedAt(mock.Anything, accountID).
				Return(nil).
				Once()

			action := &FinanceKitAddTransactions{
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
