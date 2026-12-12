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

func TestFinanceKitSync_LinkNotFound(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(nil, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            uuid.Must(uuid.NewV4()),
	}
	err := action.Perform(ctx, writer)

	require.ErrorIs(t, err, ErrFinanceKitLinkNotFound)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitSync_OwnedByAnotherKey(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)
	mockKeys := writer.APIKeys.(*storage.MockIAPIKeyWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	ownerKeyID := uuid.Must(uuid.NewV4())
	callerKeyID := uuid.Must(uuid.NewV4())

	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkAccountID,
		AccountID:           uuid.Must(uuid.NewV4()),
		APIKeyID:            ownerKeyID,
	}, nil)
	mockKeys.On("FindByID", ctx, ownerKeyID).Return(&apikeystore.APIKey{
		ID:   ownerKeyID,
		Name: "Other Phone",
	}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            callerKeyID,
	}
	err := action.Perform(ctx, writer)

	var ownedErr *AccountOwnedByAnotherKeyError
	require.ErrorAs(t, err, &ownedErr)
	assert.Equal(t, "Other Phone", ownedErr.OwnerKeyName)
	mockFK.AssertExpectations(t)
	mockKeys.AssertExpectations(t)
}

func TestFinanceKitSync_StaleSyncVersion(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	staleVersion := int64(2)

	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkAccountID,
		AccountID:           uuid.Must(uuid.NewV4()),
		APIKeyID:            keyID,
		SyncVersion:         3,
	}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		ExpectedSyncVersion: &staleVersion,
	}
	err := action.Perform(ctx, writer)

	require.ErrorIs(t, err, ErrFinanceKitSyncVersionConflict)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitSync_CreditLimitOnCashAccountRejected(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)
	mockAcc := writer.Account.(*storage.MockIAccountWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	limit := decimal.RequireFromString("1000.00")

	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkAccountID,
		AccountID:           accountID,
		APIKeyID:            keyID,
	}, nil)
	mockAcc.On("FindByIDForUpdate", ctx, accountID).Return(&account.Account{
		ID:   accountID,
		Type: account.AccountTypeCash,
	}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            keyID,
		CreditLimit:         &limit,
	}
	err := action.Perform(ctx, writer)

	require.ErrorIs(t, err, ErrFinanceKitCreditLimitOnCashAccount)
	mockFK.AssertExpectations(t)
	mockAcc.AssertExpectations(t)
}

func TestFinanceKitSync_CrossAccountTransactionLinkRejected(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	otherAccountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())

	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkAccountID,
		AccountID:           accountID,
		APIKeyID:            keyID,
	}, nil)
	mockFK.On("FindTransactionLinksByIDs", ctx, []uuid.UUID{fkTxnID}).Return(map[uuid.UUID]*fkstore.TransactionLink{
		fkTxnID: {
			FinanceKitTransactionID: fkTxnID,
			TransactionID:           uuid.Must(uuid.NewV4()),
			AccountID:               otherAccountID,
		},
	}, nil)

	action := &FinanceKitSync{
		FinanceKitAccountID:   fkAccountID,
		APIKeyID:              keyID,
		DeletedTransactionIDs: []uuid.UUID{fkTxnID},
	}
	err := action.Perform(ctx, writer)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "belongs to another account")
	mockFK.AssertExpectations(t)
}

func TestNormalizeFinanceKitBalance(t *testing.T) {
	asOf := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		accountType account.AccountType
		snapshot    *FinanceKitBalanceSnapshot
		wantAmount  *decimal.Decimal
	}{
		{
			name:        "liability uses booked debit as positive owed",
			accountType: account.AccountTypeCreditCards,
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("4000.00"), IsCredit: false, AsOf: asOf},
				Booked:    &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("1000.00"), IsCredit: false, AsOf: asOf},
			},
			wantAmount: decimalPtr("1000.00"),
		},
		{
			name:        "liability uses booked credit as negative",
			accountType: account.AccountTypeCreditCards,
			snapshot: &FinanceKitBalanceSnapshot{
				Booked: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("50.00"), IsCredit: true, AsOf: asOf},
			},
			wantAmount: decimalPtr("-50.00"),
		},
		{
			name:        "liability ignores available-only snapshot",
			accountType: account.AccountTypeCreditCards,
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("4000.00"), IsCredit: false, AsOf: asOf},
			},
			wantAmount: nil,
		},
		{
			name:        "asset prefers booked credit as positive",
			accountType: account.AccountTypeCash,
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("200.00"), IsCredit: true, AsOf: asOf},
				Booked:    &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("250.00"), IsCredit: true, AsOf: asOf},
			},
			wantAmount: decimalPtr("250.00"),
		},
		{
			name:        "asset falls back to available and maps debit as negative",
			accountType: account.AccountTypeCash,
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("15.00"), IsCredit: false, AsOf: asOf},
			},
			wantAmount: decimalPtr("-15.00"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeFinanceKitBalance(tc.accountType, tc.snapshot)
			if tc.wantAmount == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.True(t, got.Amount.Equal(*tc.wantAmount))
			assert.Equal(t, asOf, got.AsOf)
		})
	}
}

func TestFinanceKitSync_PersistsNormalizedBatchAndAdvancesState(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)
	mockTxn := writer.Transaction.(*storage.MockITransactionWriter)
	mockAcc := writer.Account.(*storage.MockIAccountWriter)
	mockSync := writer.Sync.(*storage.MockISyncWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	expectedVer := int64(4)
	nextToken := []byte("tok-5")
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	debitFKID := uuid.Must(uuid.NewV4())
	creditFKID := uuid.Must(uuid.NewV4())
	updateFKID := uuid.Must(uuid.NewV4())
	deleteFKID := uuid.Must(uuid.NewV4())
	debitTxID := uuid.Must(uuid.NewV4())
	creditTxID := uuid.Must(uuid.NewV4())
	updateTxID := uuid.Must(uuid.NewV4())
	deleteTxID := uuid.Must(uuid.NewV4())
	merchant := "Blue Bottle"
	mcc := int32(5814)
	limit := decimal.RequireFromString("8000.00")

	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkAccountID,
		AccountID:           accountID,
		APIKeyID:            keyID,
		SyncVersion:         expectedVer,
	}, nil)
	mockAcc.On("FindByIDForUpdate", ctx, accountID).Return(&account.Account{
		ID:   accountID,
		Type: account.AccountTypeCreditCards,
	}, nil)
	mockFK.On("FindTransactionLinksByIDs", ctx, []uuid.UUID{debitFKID, creditFKID, updateFKID, deleteFKID}).Return(map[uuid.UUID]*fkstore.TransactionLink{
		updateFKID: {FinanceKitTransactionID: updateFKID, TransactionID: updateTxID, AccountID: accountID},
		deleteFKID: {FinanceKitTransactionID: deleteFKID, TransactionID: deleteTxID, AccountID: accountID},
	}, nil)
	mockTxn.On("FindByIDs", ctx, []uuid.UUID{updateTxID}).Return(map[uuid.UUID]*transaction.Transaction{
		updateTxID: {
			ID:              updateTxID,
			AccountID:       accountID,
			Amount:          decimal.RequireFromString("-30.00"),
			TransactionName: "Pending Dinner",
			TransactionDate: now,
			Pending:         true,
		},
	}, nil)
	mockSync.On("FindByAccountID", ctx, accountID).Return(&syncstore.Sync{AccountID: accountID}, nil)

	mockTxn.On("Insert", ctx, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
		return c.Amount.Equal(decimal.RequireFromString("-6.50")) &&
			c.TransactionName == "Blue Bottle" &&
			c.MerchantName != nil && *c.MerchantName == "Blue Bottle" &&
			c.Pending && c.NeedsReview
	})).Return(debitTxID, nil)
	mockFK.On("CreateTransactionLink", ctx, &fkstore.TransactionLink{
		FinanceKitTransactionID: debitFKID,
		TransactionID:           debitTxID,
		AccountID:               accountID,
		MerchantCategoryCode:    &mcc,
	}).Return(nil)

	mockTxn.On("Insert", ctx, mock.MatchedBy(func(c *transaction.TransactionCreate) bool {
		return c.Amount.Equal(decimal.RequireFromString("25.00")) &&
			c.TransactionName == "Apple Cash Refund" &&
			c.MerchantName == nil &&
			!c.Pending && c.NeedsReview
	})).Return(creditTxID, nil)
	mockFK.On("CreateTransactionLink", ctx, &fkstore.TransactionLink{
		FinanceKitTransactionID: creditFKID,
		TransactionID:           creditTxID,
		AccountID:               accountID,
	}).Return(nil)

	mockTxn.On("Update", ctx, updateTxID, mock.MatchedBy(func(u *transaction.TransactionUpdate) bool {
		return u.Amount.Equal(decimal.RequireFromString("-30.00")) &&
			u.TransactionName == "Booked Dinner" &&
			!u.Pending
	})).Return(nil)
	mockFK.On("TouchTransactionLink", ctx, updateFKID).Return(nil)

	mockTxn.On("Delete", ctx, deleteTxID).Return(&transaction.Transaction{ID: deleteTxID}, nil)
	mockFK.On("DeleteTransactionLink", ctx, deleteFKID).Return(nil)

	mockAcc.On("Update", ctx, accountID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
		return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString("412.75")) &&
			u.CreditLimit != nil && u.CreditLimit.Equal(limit)
	})).Return(nil)
	mockSync.On("SetBalanceAsOf", ctx, accountID, now).Return(nil)
	mockSync.On("TouchLastSyncedAt", ctx, accountID).Return(nil)
	mockFK.On("AdvanceAccountSyncState", ctx, fkAccountID, nextToken, false).Return(int64(5), nil)

	action := &FinanceKitSync{
		FinanceKitAccountID:  fkAccountID,
		APIKeyID:             keyID,
		ExpectedSyncVersion:  &expectedVer,
		NextTransactionToken: nextToken,
		Transactions: []FinanceKitTransactionInput{
			{
				FinanceKitTransactionID: debitFKID,
				Amount:                  decimal.RequireFromString("6.50"),
				IsCredit:                false,
				Description:             "POS COFFEE",
				MerchantName:            &merchant,
				MerchantCategoryCode:    &mcc,
				TransactionDate:         now,
				Pending:                 true,
			},
			{
				FinanceKitTransactionID: creditFKID,
				Amount:                  decimal.RequireFromString("25.00"),
				IsCredit:                true,
				Description:             "Apple Cash Refund",
				TransactionDate:         now,
				Pending:                 false,
			},
			{
				FinanceKitTransactionID: updateFKID,
				Amount:                  decimal.RequireFromString("30.00"),
				IsCredit:                false,
				Description:             "Booked Dinner",
				TransactionDate:         now,
				Pending:                 false,
			},
		},
		DeletedTransactionIDs: []uuid.UUID{deleteFKID},
		BalanceSnapshot: &FinanceKitBalanceSnapshot{
			Booked: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("412.75"), IsCredit: false, AsOf: now},
		},
		CreditLimit: &limit,
	}

	require.NoError(t, action.Perform(ctx, writer))
	assert.Equal(t, int32(2), action.Inserted)
	assert.Equal(t, int32(1), action.Updated)
	assert.Equal(t, int32(1), action.Deleted)
	assert.Equal(t, int32(0), action.Unchanged)
	assert.Equal(t, int64(5), action.SyncVersion)

	mockFK.AssertExpectations(t)
	mockTxn.AssertExpectations(t)
	mockAcc.AssertExpectations(t)
	mockSync.AssertExpectations(t)
}

func TestFinanceKitSync_ReconcileRemovesOrphanAndClearsNeedsReconcile(t *testing.T) {
	ctx := context.Background()
	writer := storage.NewWriterForTest()
	mockFK := writer.FinanceKit.(*storage.MockIFinanceKitWriter)
	mockTxn := writer.Transaction.(*storage.MockITransactionWriter)
	mockSync := writer.Sync.(*storage.MockISyncWriter)

	fkAccountID := uuid.Must(uuid.NewV4())
	accountID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	presentFKID := uuid.Must(uuid.NewV4())
	orphanFKID := uuid.Must(uuid.NewV4())
	orphanTxID := uuid.Must(uuid.NewV4())

	mockFK.On("FindAccountLinkForUpdate", ctx, fkAccountID).Return(&fkstore.AccountLink{
		FinanceKitAccountID: fkAccountID,
		AccountID:           accountID,
		APIKeyID:            keyID,
		SyncVersion:         1,
	}, nil)
	mockFK.On("ListTransactionLinksByAccountID", ctx, accountID).Return([]*fkstore.TransactionLink{
		{FinanceKitTransactionID: presentFKID, TransactionID: uuid.Must(uuid.NewV4()), AccountID: accountID},
		{FinanceKitTransactionID: orphanFKID, TransactionID: orphanTxID, AccountID: accountID},
	}, nil)
	mockTxn.On("Delete", ctx, orphanTxID).Return(&transaction.Transaction{ID: orphanTxID}, nil)
	mockFK.On("DeleteTransactionLink", ctx, orphanFKID).Return(nil)
	mockSync.On("TouchLastSyncedAt", ctx, accountID).Return(nil)
	mockFK.On("AdvanceAccountSyncState", ctx, fkAccountID, []byte(nil), true).Return(int64(2), nil)

	action := &FinanceKitSync{
		FinanceKitAccountID:   fkAccountID,
		APIKeyID:              keyID,
		Reconcile:             true,
		PresentTransactionIDs: []uuid.UUID{presentFKID},
	}

	require.NoError(t, action.Perform(ctx, writer))
	assert.Equal(t, int32(1), action.Deleted)
	assert.Equal(t, int64(2), action.SyncVersion)

	mockFK.AssertExpectations(t)
	mockTxn.AssertExpectations(t)
	mockSync.AssertExpectations(t)
}

func decimalPtr(s string) *decimal.Decimal {
	d := decimal.RequireFromString(s)
	return &d
}
