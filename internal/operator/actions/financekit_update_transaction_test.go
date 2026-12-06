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
	"github.com/carson-networks/budget-server/internal/storage/transaction"
)

func TestFinanceKitUpdateTransaction_Perform_PendingToBookedWithAmountChange(t *testing.T) {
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

func TestFinanceKitUpdateTransaction_Perform_NoOpWhenUnchanged(t *testing.T) {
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

func TestFinanceKitUpdateTransaction_Perform_NotFound(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())

	wt := storage.NewWriterForTest()
	mockTxn := wt.Transaction.(*storage.MockITransactionWriter)
	mockTxn.EXPECT().FindByID(mock.Anything, txID).Return(nil, nil)

	syncer := &financeKitSyncer{writer: wt}
	_, err := syncer.updateTransactionIfChanged(context.Background(), txID, uuid.Must(uuid.NewV4()), decimal.Zero, "", nil, time.Time{}, false)
	assert.Error(t, err)
	mockTxn.AssertNotCalled(t, "Update")
}

func TestFinanceKitUpdateTransaction_Perform_Errors(t *testing.T) {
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
