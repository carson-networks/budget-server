package actions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

func TestFinanceKitSyncer_UpdateTransaction_PendingToBookedWithAmountChange(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	catID := uuid.Must(uuid.NewV4())
	merchant := "Coffee Shop"
	date := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().
		FindByID(mock.Anything, txID).
		Return(&transaction.Transaction{
			ID:              txID,
			CategoryID:      &catID,
			Amount:          decimal.RequireFromString("-5.00"),
			TransactionName: merchant,
			MerchantName:    &merchant,
			TransactionDate: date,
			NeedsReview:     false,
			Pending:         true,
		}, nil)
	mockTxn.EXPECT().
		Update(mock.Anything, txID, &transaction.TransactionUpdate{
			Amount:          decimal.RequireFromString("-6.25"),
			TransactionName: merchant,
			MerchantName:    &merchant,
			TransactionDate: date,
			Pending:         false,
		}).
		Return(nil)
	mockFK.EXPECT().
		TouchTransactionLink(mock.Anything, fkTxnID).
		Return(nil)

	syncer := &financeKitSyncer{writer: wt}
	updated, err := syncer.updateTransactionIfChanged(
		context.Background(),
		txID,
		fkTxnID,
		decimal.RequireFromString("-6.25"),
		merchant,
		&merchant,
		date,
		false,
	)
	require.NoError(t, err)
	assert.True(t, updated)
	mockTxn.AssertExpectations(t)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitSyncer_UpdateTransaction_NoOpWhenUnchanged(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	merchant := "Coffee Shop"
	date := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().
		FindByID(mock.Anything, txID).
		Return(&transaction.Transaction{
			ID:              txID,
			Amount:          decimal.RequireFromString("-5.00"),
			TransactionName: merchant,
			MerchantName:    &merchant,
			TransactionDate: date,
			Pending:         true,
		}, nil)

	syncer := &financeKitSyncer{writer: wt}
	updated, err := syncer.updateTransactionIfChanged(
		context.Background(),
		txID,
		fkTxnID,
		decimal.RequireFromString("-5.0"),
		merchant,
		&merchant,
		date.In(time.FixedZone("CDT", -5*3600)),
		true,
	)
	require.NoError(t, err)
	assert.False(t, updated)
	mockTxn.AssertNotCalled(t, "Update")
	mockFK.AssertNotCalled(t, "TouchTransactionLink")
}

func TestFinanceKitSyncer_UpdateTransaction_NotFound(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockTxn.EXPECT().FindByID(mock.Anything, txID).Return(nil, nil)

	syncer := &financeKitSyncer{writer: wt}
	_, err := syncer.updateTransactionIfChanged(context.Background(), txID, uuid.Must(uuid.NewV4()), decimal.Zero, "", nil, time.Time{}, false)
	assert.Error(t, err)
	mockTxn.AssertNotCalled(t, "Update")
}

func TestFinanceKitSyncer_UpdateTransaction_Errors(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	findErr := errors.New("find failed")
	updateErr := errors.New("update failed")
	touchErr := errors.New("touch failed")

	wt1 := storage.NewWriterForTest()
	wt1.Transaction.(*storage.MockITransactionWriter).EXPECT().FindByID(mock.Anything, txID).Return(nil, findErr)
	_, err1 := (&financeKitSyncer{writer: wt1}).updateTransactionIfChanged(context.Background(), txID, fkTxnID, decimal.Zero, "", nil, time.Time{}, false)
	assert.ErrorIs(t, err1, findErr)

	wt2 := storage.NewWriterForTest()
	mockTxn2 := wt2.Transaction.(*storage.MockITransactionWriter)
	mockTxn2.EXPECT().FindByID(mock.Anything, txID).Return(&transaction.Transaction{ID: txID, Pending: true}, nil)
	mockTxn2.EXPECT().Update(mock.Anything, txID, mock.Anything).Return(updateErr)
	_, err2 := (&financeKitSyncer{writer: wt2}).updateTransactionIfChanged(context.Background(), txID, fkTxnID, decimal.Zero, "", nil, time.Time{}, false)
	assert.ErrorIs(t, err2, updateErr)

	wt3 := storage.NewWriterForTest()
	mockTxn3 := wt3.Transaction.(*storage.MockITransactionWriter)
	mockFK3 := wt3.FinanceKit.(*storage.MockIFinanceKitWriter)
	mockTxn3.EXPECT().FindByID(mock.Anything, txID).Return(&transaction.Transaction{ID: txID, Pending: true}, nil)
	mockTxn3.EXPECT().Update(mock.Anything, txID, mock.Anything).Return(nil)
	mockFK3.EXPECT().TouchTransactionLink(mock.Anything, fkTxnID).Return(touchErr)
	_, err3 := (&financeKitSyncer{writer: wt3}).updateTransactionIfChanged(context.Background(), txID, fkTxnID, decimal.Zero, "", nil, time.Time{}, false)
	assert.ErrorIs(t, err3, touchErr)
}

func TestFinanceKitSyncer_RemoveTransaction_Success(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().Delete(mock.Anything, txID).Return(&transaction.Transaction{ID: txID}, nil)
	mockFK.EXPECT().DeleteTransactionLink(mock.Anything, fkTxnID).Return(nil)

	syncer := &financeKitSyncer{writer: wt}
	require.NoError(t, syncer.removeTransaction(context.Background(), txID, fkTxnID))
	mockTxn.AssertExpectations(t)
	mockFK.AssertExpectations(t)
}

func TestFinanceKitSyncer_RemoveTransaction_DeleteError(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	deleteErr := errors.New("delete failed")

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().Delete(mock.Anything, txID).Return(nil, deleteErr)

	syncer := &financeKitSyncer{writer: wt}
	assert.ErrorIs(t, syncer.removeTransaction(context.Background(), txID, fkTxnID), deleteErr)
	mockFK.AssertNotCalled(t, "DeleteTransactionLink")
}

func TestFinanceKitSyncer_RemoveTransaction_DeleteLinkError(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	fkTxnID := uuid.Must(uuid.NewV4())
	linkErr := errors.New("link delete failed")

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockFK := wt.FinanceKit.(*storage.MockIFinanceKitWriter)

	mockTxn.EXPECT().Delete(mock.Anything, txID).Return(&transaction.Transaction{ID: txID}, nil)
	mockFK.EXPECT().DeleteTransactionLink(mock.Anything, fkTxnID).Return(linkErr)

	syncer := &financeKitSyncer{writer: wt}
	assert.ErrorIs(t, syncer.removeTransaction(context.Background(), txID, fkTxnID), linkErr)
}

func TestFinanceKitSyncer_ApplyBalanceAndLimit_LiabilityBookedOnlyAndSign(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		snapshot    *FinanceKitBalanceSnapshot
		wantUpdated bool
		wantBalance string
	}{
		{
			name: "debit booked is positive owed",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("900.00"), IsCredit: false, AsOf: t0},
				Booked:    &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("100.00"), IsCredit: false, AsOf: t0},
			},
			wantUpdated: true,
			wantBalance: "100.00",
		},
		{
			name: "credit booked is negative owed",
			snapshot: &FinanceKitBalanceSnapshot{
				Booked: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("25.50"), IsCredit: true, AsOf: t0},
			},
			wantUpdated: true,
			wantBalance: "-25.50",
		},
		{
			name: "available ignored when booked absent",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("900.00"), IsCredit: false, AsOf: t0},
			},
			wantUpdated: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := storage.NewWriterForTest()
			accID := uuid.Must(uuid.NewV4())
			accMock := w.Account.(*storage.MockIAccountWriter)
			accMock.EXPECT().
				FindByIDForUpdate(mock.Anything, accID).
				Return(&account.Account{ID: accID, Type: account.AccountTypeCreditCards}, nil).
				Once()

			if tc.wantUpdated {
				w.Sync.(*storage.MockISyncWriter).EXPECT().
					FindByAccountID(mock.Anything, accID).
					Return(&syncstore.Sync{AccountID: accID}, nil).
					Once()
				accMock.EXPECT().
					Update(mock.Anything, accID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
						return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString(tc.wantBalance))
					})).
					Return(nil).
					Once()
				w.Sync.(*storage.MockISyncWriter).EXPECT().
					SetBalanceAsOf(mock.Anything, accID, t0).
					Return(nil).
					Once()
			}

			syncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: accID}}
			err := syncer.applyBalanceAndLimit(context.Background(), tc.snapshot, nil)
			require.NoError(t, err)
			accMock.AssertExpectations(t)
		})
	}
}

func TestFinanceKitSyncer_ApplyBalanceAndLimit_AssetBookedFallbackAndSign(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		snapshot    *FinanceKitBalanceSnapshot
		wantBalance string
	}{
		{
			name: "booked preferred over available when credit",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("50.00"), IsCredit: true, AsOf: t0},
				Booked:    &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("120.00"), IsCredit: true, AsOf: t0},
			},
			wantBalance: "120.00",
		},
		{
			name: "falls back to available when booked absent",
			snapshot: &FinanceKitBalanceSnapshot{
				Available: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("75.25"), IsCredit: true, AsOf: t0},
			},
			wantBalance: "75.25",
		},
		{
			name: "debit on asset is negative",
			snapshot: &FinanceKitBalanceSnapshot{
				Booked: &FinanceKitBalanceEntry{Amount: decimal.RequireFromString("15.00"), IsCredit: false, AsOf: t0},
			},
			wantBalance: "-15.00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := storage.NewWriterForTest()
			accID := uuid.Must(uuid.NewV4())
			accMock := w.Account.(*storage.MockIAccountWriter)
			accMock.EXPECT().
				FindByIDForUpdate(mock.Anything, accID).
				Return(&account.Account{ID: accID, Type: account.AccountTypeCash}, nil).
				Once()
			w.Sync.(*storage.MockISyncWriter).EXPECT().
				FindByAccountID(mock.Anything, accID).
				Return(&syncstore.Sync{AccountID: accID}, nil).
				Once()
			accMock.EXPECT().
				Update(mock.Anything, accID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
					return u.Balance != nil && u.Balance.Equal(decimal.RequireFromString(tc.wantBalance))
				})).
				Return(nil).
				Once()
			w.Sync.(*storage.MockISyncWriter).EXPECT().
				SetBalanceAsOf(mock.Anything, accID, t0).
				Return(nil).
				Once()

			syncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: accID}}
			err := syncer.applyBalanceAndLimit(context.Background(), tc.snapshot, nil)
			require.NoError(t, err)
			accMock.AssertExpectations(t)
		})
	}
}

func TestFinanceKitSyncer_ApplyBalanceAndLimit_StaleAsOfIgnored(t *testing.T) {
	w := storage.NewWriterForTest()
	accID := uuid.Must(uuid.NewV4())
	existingAsOf := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	olderAsOf := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

	w.Account.(*storage.MockIAccountWriter).EXPECT().
		FindByIDForUpdate(mock.Anything, accID).
		Return(&account.Account{
			ID:   accID,
			Type: account.AccountTypeCash,
		}, nil).
		Once()
	w.Sync.(*storage.MockISyncWriter).EXPECT().
		FindByAccountID(mock.Anything, accID).
		Return(&syncstore.Sync{
			AccountID:   accID,
			BalanceAsOf: &existingAsOf,
		}, nil).
		Once()

	syncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: accID}}
	err := syncer.applyBalanceAndLimit(context.Background(), &FinanceKitBalanceSnapshot{
		Booked: &FinanceKitBalanceEntry{
			Amount:   decimal.RequireFromString("200.00"),
			IsCredit: true,
			AsOf:     olderAsOf,
		},
	}, nil)
	require.NoError(t, err)
	w.Account.(*storage.MockIAccountWriter).AssertNotCalled(t, "Update")
}

func TestFinanceKitSyncer_ApplyBalanceAndLimit_CreditLimitCardAndCash(t *testing.T) {
	limit := decimal.RequireFromString("5000.00")

	w := storage.NewWriterForTest()
	cardID := uuid.Must(uuid.NewV4())
	cardMock := w.Account.(*storage.MockIAccountWriter)
	cardMock.EXPECT().
		FindByIDForUpdate(mock.Anything, cardID).
		Return(&account.Account{ID: cardID, Type: account.AccountTypeCreditCards}, nil).
		Once()
	cardMock.EXPECT().
		Update(mock.Anything, cardID, mock.MatchedBy(func(u *account.AccountUpdate) bool {
			return u.CreditLimit != nil && u.CreditLimit.Equal(limit) && u.Balance == nil
		})).
		Return(nil).
		Once()

	cardSyncer := &financeKitSyncer{writer: w, link: &fkstore.AccountLink{AccountID: cardID}}
	require.NoError(t, cardSyncer.applyBalanceAndLimit(context.Background(), nil, &limit))
	cardMock.AssertExpectations(t)

	wCash := storage.NewWriterForTest()
	cashID := uuid.Must(uuid.NewV4())
	wCash.Account.(*storage.MockIAccountWriter).EXPECT().
		FindByIDForUpdate(mock.Anything, cashID).
		Return(&account.Account{ID: cashID, Type: account.AccountTypeCash}, nil).
		Once()

	cashSyncer := &financeKitSyncer{writer: wCash, link: &fkstore.AccountLink{AccountID: cashID}}
	err := cashSyncer.applyBalanceAndLimit(context.Background(), nil, &limit)
	require.ErrorIs(t, err, ErrFinanceKitCreditLimitOnCashAccount)
}
